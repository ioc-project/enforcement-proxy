// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/openshellmiddleware"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func (d *DockerRuntime) ResolveOpenShellMetadata(ctx context.Context, ids IdentityConfig, model ComposeModel) (ComposeModel, error) {
	// Reuse immutable image and effective entrypoint/command resolution. Only the
	// packaged CLI is an additional component; no unowned application is started.
	copyModel := model
	copyModel.Services = map[string]ComposeService{}
	for name, service := range model.Services {
		copyModel.Services[name] = service
	}
	gateway := copyModel.Services[d.Setup.GatewayService]
	deps := gateway.DependsOn
	gateway.DependsOn = map[string]ComposeDependency{openShellClient: {Condition: "service_started"}}
	copyModel.Services[d.Setup.GatewayService] = gateway
	resolved, err := d.ResolveReplicaMetadata(ctx, ids, copyModel)
	if err != nil {
		return model, err
	}
	gateway = resolved.Services[d.Setup.GatewayService]
	gateway.DependsOn = deps
	resolved.Services[d.Setup.GatewayService] = gateway
	for _, id := range ids.Workloads {
		name := strings.SplitN(id.Reference, "/service:", 2)[1]
		s := resolved.Services[name]
		if s.Healthcheck == nil || len(s.Healthcheck.Test) == 0 {
			raw, err := d.execute(ctx, "read OpenShell image readiness", dockerReadTimeout, "image", "inspect", "--format", `{{json .Config.Healthcheck.Test}}`, s.ImageID)
			if err != nil {
				return model, err
			}
			var probe []string
			if json.Unmarshal(raw, &probe) != nil {
				return model, errors.New("invalid OpenShell image readiness metadata")
			}
			s.Healthcheck = &ComposeHealthcheck{Test: probe}
		}
		if len(s.Healthcheck.Test) > 1 && s.Healthcheck.Test[0] == "CMD-SHELL" {
			raw, err := d.execute(ctx, "read OpenShell image shell", dockerReadTimeout, "image", "inspect", "--format", `{{json .Config.Shell}}`, s.ImageID)
			if err != nil {
				return model, err
			}
			var shell []string
			if json.Unmarshal(raw, &shell) != nil || (len(shell) > 0 && shell[0] == "") {
				return model, errors.New("invalid OpenShell image shell metadata")
			}
			if len(shell) == 0 {
				shell = []string{"/bin/sh", "-c"}
			}
			// Docker prepends the image shell without joining probe arguments.
			// Resolve once before planning; qualification only executes this argv.
			probe := *s.Healthcheck
			probe.Test = append(append([]string{"CMD"}, shell...), probe.Test[1:]...)
			s.Healthcheck = &probe
		}
		resolved.Services[name] = s
	}
	return resolved, nil
}

func (d *DockerRuntime) ApplyOpenShell(ctx context.Context, plan HTTPPlan, override string, retired []string) error {
	if d.Setup.Adapter != "openshell" || plan.OpenShell == nil || override != d.overridePath(plan) {
		return errors.New("invalid scoped OpenShell generation")
	}
	if err := d.RetireOpenShell(ctx); err != nil {
		return err
	}
	services := append(slices.Clone(retired), materialSortedNames(plan.Workloads)...)
	slices.Sort(services)
	services = slices.Compact(services)
	if err := d.removeOpenShellOriginals(ctx, services); err != nil {
		return err
	}
	if err := d.stopCompose(ctx, []string{d.Setup.GatewayService}); err != nil {
		return err
	}
	args, err := d.composeArgs(override)
	if err != nil {
		return err
	}
	if _, err := d.execute(ctx, "start packaged OpenShell client", 30*time.Second, append(slices.Clone(args), "up", "-d", "--no-deps", "--no-build", "--pull", "never", "--force-recreate", openShellClient)...); err != nil {
		return err
	}
	ids, err := d.execute(ctx, "locate OpenShell client", dockerReadTimeout, append(slices.Clone(args), "ps", "--all", "--quiet", "--no-trunc", openShellClient)...)
	if err != nil {
		return err
	}
	clientID, clientIP, err := d.inspectOpenShellClient(ctx, strings.TrimSpace(string(ids)))
	if err != nil {
		return err
	}
	r := openShellReceipt{Version: 1, Generation: plan.Generation, ClientID: clientID, ClientIP: clientIP, Gateway: plan.OpenShell.Options, Sandboxes: map[string]openShellSandbox{}, Tunnels: plan.OpenShell.Tunnels, Files: map[string]string{}}
	base := filepath.Join(d.Setup.OutputDirectory, "openshell")
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	// Persist the client and generation before creation. A crash after gateway
	// commit but before its response is recovered through label-scoped inventory.
	if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
		return err
	}
	if _, err := d.executePlatform(ctx, "wait for OpenShell client initialization", 10*time.Second, "exec", clientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--client-healthcheck"); err != nil {
		return err
	}
	version, err := d.executePlatform(ctx, "verify pinned OpenShell CLI", dockerReadTimeout, "exec", clientID, "openshell", "--version")
	if err != nil || strings.TrimSpace(string(version)) != "openshell 0.1.6" {
		return errors.New("pinned OpenShell CLI v0.1.6 required")
	}
	model, _, err := d.Model(ctx)
	if err != nil {
		return err
	}
	for _, key := range materialSortedNames(plan.OpenShell.Sandboxes) {
		w := plan.OpenShell.Sandboxes[key]
		// v0.1.6 sandbox exec clears OCI image ENV. Supply image defaults as
		// sandbox environment so the application and readiness probes agree.
		environment, err := d.openShellImageEnvironment(ctx, w.Image)
		if err != nil {
			return err
		}
		for key, value := range model.Services[w.Service].Environment {
			environment[key] = value
		}
		for key, value := range w.Environment {
			environment[key] = strings.ReplaceAll(value, openShellIngressHost, clientIP)
		}
		path, bindings, err := openShellApplicationEnvironment(base, environment)
		if err != nil {
			return err
		}
		command := []string{"sandbox", "create", "--name", w.Name, "--from", w.Image, "--policy", filepath.Join(d.Setup.OutputDirectory, openShellGenerations, plan.Generation, "deny.json"), "--output", "json", "--detach", "--no-auto-providers", "--restart-policy", "never", "--approval-mode", "manual", "--label", openShellOwnerLabel + "=" + d.openShellOwner(), "--label", openShellGenerationLabel + "=" + plan.Generation, "--label", openShellServiceLabel + "=" + w.Service}
		for _, binding := range bindings {
			command = append(command, "--env-from", binding)
		}
		command = append(command, "--", "/bin/sh", "-c", `while [ ! -f "$1" ]; do /bin/sleep 0.1; done; shift; exec "$@"`, "ioc-startup", "/tmp/ioc-release-"+plan.Generation)
		command = append(command, w.Argv...)
		raw, createErr := d.openShellCommand(ctx, r, 210*time.Second, path, false, command...)
		os.Remove(path)
		if createErr != nil {
			return createErr
		}
		var created openShellStatus
		if decodeOpenShell(raw, &created) != nil || !openShellUUID.MatchString(created.ID) || created.Name != w.Name || created.Labels[openShellOwnerLabel] != d.openShellOwner() || created.Labels[openShellGenerationLabel] != plan.Generation || created.Labels[openShellServiceLabel] != w.Service || created.Workspace != "default" {
			return errors.New("OpenShell create did not return an authenticated owned sandbox UUID")
		}
		r.Sandboxes[key] = openShellSandbox{WorkloadRef: w.WorkloadRef, ID: created.ID, Name: w.Name, Service: w.Service}
		if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
			return err
		}
	}
	applied := filepath.Join(base, plan.Generation)
	if err := os.Mkdir(applied, 0755); err != nil {
		return err
	}
	config := openshellmiddleware.Config{GatewayID: r.Gateway.GatewayID, Audience: r.Gateway.Audience, PublicKeyFile: "/run/openshell-trust/gateway-public.pem", Activation: &runtimegate.Reference{Path: "/etc/ioc/control/control.json", Epoch: plan.OpenShell.Epoch, Generation: plan.Generation}}
	for _, key := range materialSortedNames(plan.OpenShell.Sandboxes) {
		w := plan.OpenShell.Sandboxes[key]
		routes := slices.Clone(w.Routes)
		for i := range routes {
			if routes[i].Host == openShellIngressHost {
				routes[i].Host = clientIP
			}
		}
		for _, telemetry := range w.Telemetry {
			for _, route := range routes {
				if telemetry.Host == route.Host {
					return errors.New("telemetry collides with business middleware selector")
				}
			}
		}
		config.Sandboxes = append(config.Sandboxes, openshellmiddleware.Sandbox{WorkloadRef: w.WorkloadRef, ID: r.Sandboxes[key].ID, MASID: plan.OpenShell.MASID, AgentID: w.AgentID, Routes: routes})
		policy := openShellPolicy(routes, w.Telemetry, r.Gateway.Middleware)
		if err := atomicControlFile(filepath.Join(applied, key+".json"), policy, 0644); err != nil {
			return err
		}
	}
	if err := config.Validate(); err != nil {
		return err
	}
	if err := atomicControlFile(filepath.Join(applied, "config.json"), config, 0644); err != nil {
		return err
	}
	for _, name := range append([]string{"config"}, materialSortedNames(plan.OpenShell.Sandboxes)...) {
		raw, err := os.ReadFile(filepath.Join(applied, name+".json"))
		if err != nil {
			return err
		}
		r.Files[name+".json"] = materialDigest(raw)
	}
	if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
		return err
	}
	if _, err := d.execute(ctx, "start UUID-bound OpenShell middleware", 60*time.Second, append(slices.Clone(args), "up", "-d", "--wait", "--wait-timeout", "30", "--no-deps", "--no-build", "--pull", "never", "--force-recreate", d.Setup.GatewayService)...); err != nil {
		return err
	}
	for _, key := range materialSortedNames(plan.OpenShell.Sandboxes) {
		sandbox := r.Sandboxes[key]
		if err := d.installOpenShellPolicy(ctx, r, sandbox.Name, filepath.Join(applied, key+".json")); err != nil {
			return err
		}
	}
	if err := d.waitOpenShellPolicies(ctx, plan, r); err != nil {
		return err
	}
	for _, key := range materialSortedNames(r.Sandboxes) {
		if _, err := d.verifyOpenShellContainer(ctx, r.Sandboxes[key].ID, plan.OpenShell.Sandboxes[key].Image); err != nil {
			return err
		}
	}
	if _, err := d.executePlatform(ctx, "start OpenShell service tunnels", 10*time.Second, "exec", "--detach", clientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", d.openShellReceiptPath()); err != nil {
		return err
	}
	groups, err := openShellStartupGroups(plan.OpenShell.Sandboxes)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(90 * time.Second)
	for _, group := range groups {
		for _, key := range group {
			if _, err := d.openShellCommand(ctx, r, 10*time.Second, "", false, "sandbox", "exec", r.Sandboxes[key].Name, "--no-tty", "--no-login-shell", "--timeout", "5", "--", "/bin/sh", "-c", `: > "$1"`, "ioc-release", "/tmp/ioc-release-"+plan.Generation); err != nil {
				return err
			}
		}
		// A dependent process is never released before every dependency replica
		// is healthy. Failure leaves the business lease inactive.
		for {
			if err := d.checkOpenShellProbeGroup(ctx, plan, r, group); err == nil {
				break
			}
			if !time.Now().Before(deadline) {
				return errors.New("OpenShell application readiness did not qualify")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	return nil
}

func (d *DockerRuntime) openShellImageEnvironment(ctx context.Context, image string) (map[string]string, error) {
	raw, err := d.execute(ctx, "read OpenShell image environment", dockerReadTimeout, "image", "inspect", "--format", `{{json .Config.Env}}`, image)
	if err != nil {
		return nil, err
	}
	var entries []string
	if json.Unmarshal(raw, &entries) != nil {
		return nil, errors.New("invalid OpenShell image environment metadata")
	}
	environment := make(map[string]string, len(entries))
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			return nil, errors.New("invalid OpenShell image environment entry")
		}
		// Match v0.1.6 canonical process defaults; explicit Compose values
		// are merged later. Reserved control variables must remain upstream-owned.
		if strings.HasPrefix(key, "OPENSHELL_") || key == "HOME" || key == "USER" || key == "SHELL" || key == "TERM" {
			continue
		}
		environment[key] = value
	}
	return environment, nil
}

func (d *DockerRuntime) installOpenShellPolicy(ctx context.Context, r openShellReceipt, name, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The gateway's middleware channel may still be backing off after restart.
		// Reinstall only the same immutable policy; qualification remains separate.
		if _, err := d.openShellCommand(ctx, r, 10*time.Second, "", false, "policy", "set", name, "--policy", path); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (d *DockerRuntime) waitOpenShellPolicies(ctx context.Context, plan HTTPPlan, r openShellReceipt) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		ready := true
		for _, key := range materialSortedNames(r.Sandboxes) {
			bound := r.Sandboxes[key]
			status, err := d.openShellGet(ctx, r, bound.Name)
			if err != nil {
				return err
			}
			if status.ID != bound.ID || status.Labels[openShellOwnerLabel] != d.openShellOwner() || status.Labels[openShellGenerationLabel] != plan.Generation {
				return errors.New("OpenShell sandbox changed before startup release")
			}
			policy, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation, key+".json"))
			if err != nil {
				return err
			}
			if status.Admission.State != "accepted" || status.PolicySource != "sandbox" || status.Revision == 0 || status.Admission.PolicyVersion != status.Revision || !openShellPolicyMatches(policy, status.Policy) {
				ready = false
			}
		}
		if ready {
			return nil
		}
		if !time.Now().Before(deadline) {
			return errors.New("OpenShell policy admission not qualified before startup release")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
