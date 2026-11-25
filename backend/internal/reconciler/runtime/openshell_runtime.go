// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/observation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

// Native CLI operations use the current installation scope and existing runtime
// execution boundaries. Installation state and activation remain with the controller.
func (d *DockerRuntime) OpenShellClient() *native.Client {
	return &native.Client{Scope: native.Scope{
		Installation: d.Setup.Installation, Project: d.Setup.Project,
		ProjectDirectory: d.Setup.ProjectDirectory, OutputDirectory: d.Setup.OutputDirectory,
	}, Executor: d}
}

func (d *DockerRuntime) ResolveOpenShellMetadata(ctx context.Context, ids declaration.IdentityConfig, model planmodel.ComposeModel) (planmodel.ComposeModel, error) {
	// Reuse immutable image and effective entrypoint/command resolution. Only the
	// packaged CLI is an additional component; no unowned application is started.
	copyModel := model
	copyModel.Services = map[string]planmodel.ComposeService{}
	for name, service := range model.Services {
		copyModel.Services[name] = service
	}
	gateway := copyModel.Services[d.Setup.GatewayService]
	deps := gateway.DependsOn
	gateway.DependsOn = map[string]planmodel.ComposeDependency{planmodel.OpenShellClient: {Condition: "service_started"}}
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
			raw, err := d.Execute(ctx, "read OpenShell image readiness", docker.ReadTimeout, "image", "inspect", "--format", `{{json .Config.Healthcheck.Test}}`, s.ImageID)
			if err != nil {
				return model, err
			}
			var probe []string
			if json.Unmarshal(raw, &probe) != nil {
				return model, errors.New("invalid OpenShell image readiness metadata")
			}
			s.Healthcheck = &planmodel.ComposeHealthcheck{Test: probe}
		}
		if len(s.Healthcheck.Test) > 1 && s.Healthcheck.Test[0] == "CMD-SHELL" {
			raw, err := d.Execute(ctx, "read OpenShell image shell", docker.ReadTimeout, "image", "inspect", "--format", `{{json .Config.Shell}}`, s.ImageID)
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

func (d *DockerRuntime) ApplyOpenShell(ctx context.Context, plan planmodel.HTTPPlan, override string, retired []string) error {
	if d.Setup.Adapter != "openshell" || plan.OpenShell == nil || override != d.overridePath(plan) {
		return errors.New("invalid scoped OpenShell generation")
	}
	if err := d.RetireOpenShell(ctx); err != nil {
		return err
	}
	services := append(slices.Clone(retired), contract.SortedNames(plan.Workloads)...)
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
	if _, err := d.Execute(ctx, "start packaged OpenShell client", 30*time.Second, append(slices.Clone(args), "up", "-d", "--no-deps", "--no-build", "--pull", "never", "--force-recreate", planmodel.OpenShellClient)...); err != nil {
		return err
	}
	ids, err := d.Execute(ctx, "locate OpenShell client", docker.ReadTimeout, append(slices.Clone(args), "ps", "--all", "--quiet", "--no-trunc", planmodel.OpenShellClient)...)
	if err != nil {
		return err
	}
	clientID, clientIP, err := d.OpenShellClient().Inspect(ctx, strings.TrimSpace(string(ids)))
	if err != nil {
		return err
	}
	r := native.Receipt{Version: 1, Generation: plan.Generation, ClientID: clientID, ClientIP: clientIP, Gateway: plan.OpenShell.Options, Sandboxes: map[string]native.Sandbox{}, Tunnels: plan.OpenShell.Tunnels, Files: map[string]string{}}
	base := filepath.Join(d.Setup.OutputDirectory, "openshell")
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	// Persist the client and generation before creation. A crash after gateway
	// commit but before its response is recovered through label-scoped inventory.
	if err := artifactfs.AtomicJSON(d.OpenShellClient().ReceiptPath(), r, 0600); err != nil {
		return err
	}
	if _, err := d.ExecutePlatform(ctx, "wait for OpenShell client initialization", 10*time.Second, "exec", clientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--client-healthcheck"); err != nil {
		return err
	}
	version, err := d.ExecutePlatform(ctx, "verify pinned OpenShell CLI", docker.ReadTimeout, "exec", clientID, "openshell", "--version")
	if err != nil || strings.TrimSpace(string(version)) != "openshell 0.1.6" {
		return errors.New("pinned OpenShell CLI v0.1.6 required")
	}
	model, _, err := d.Model(ctx)
	if err != nil {
		return err
	}
	for _, key := range contract.SortedNames(plan.OpenShell.Sandboxes) {
		w := plan.OpenShell.Sandboxes[key]
		// v0.1.6 sandbox exec clears OCI image ENV. Supply image defaults as
		// sandbox environment so the application and readiness probes agree.
		environment, err := d.OpenShellClient().ImageEnvironment(ctx, w.Image)
		if err != nil {
			return err
		}
		for key, value := range model.Services[w.Service].Environment {
			environment[key] = value
		}
		for key, value := range w.Environment {
			environment[key] = strings.ReplaceAll(value, planmodel.OpenShellIngressHost, clientIP)
		}
		path, bindings, err := native.ApplicationEnvironment(base, environment)
		if err != nil {
			return err
		}
		command := []string{"sandbox", "create", "--name", w.Name, "--from", w.Image, "--policy", filepath.Join(d.Setup.OutputDirectory, materializer.OpenShellGenerations, plan.Generation, "deny.json"), "--output", "json", "--detach", "--no-auto-providers", "--restart-policy", "never", "--approval-mode", "manual", "--label", native.OwnerLabel + "=" + d.OpenShellClient().Owner(), "--label", native.GenerationLabel + "=" + plan.Generation, "--label", native.ServiceLabel + "=" + w.Service}
		for _, binding := range bindings {
			command = append(command, "--env-from", binding)
		}
		command = append(command, "--", "/bin/sh", "-c", `while [ ! -f "$1" ]; do /bin/sleep 0.1; done; shift; exec "$@"`, "ioc-startup", "/tmp/ioc-release-"+plan.Generation)
		command = append(command, w.Argv...)
		raw, createErr := d.OpenShellClient().Command(ctx, r, 210*time.Second, path, false, command...)
		os.Remove(path)
		if createErr != nil {
			return createErr
		}
		var created native.Status
		if native.Decode(raw, &created) != nil || !native.UUID.MatchString(created.ID) || created.Name != w.Name || created.Labels[native.OwnerLabel] != d.OpenShellClient().Owner() || created.Labels[native.GenerationLabel] != plan.Generation || created.Labels[native.ServiceLabel] != w.Service || created.Workspace != "default" {
			return errors.New("OpenShell create did not return an authenticated owned sandbox UUID")
		}
		r.Sandboxes[key] = native.Sandbox{WorkloadRef: w.WorkloadRef, ID: created.ID, Name: w.Name, Service: w.Service}
		if err := artifactfs.AtomicJSON(d.OpenShellClient().ReceiptPath(), r, 0600); err != nil {
			return err
		}
	}
	applied := filepath.Join(base, plan.Generation)
	if err := os.Mkdir(applied, 0755); err != nil {
		return err
	}
	config := openshellmiddleware.Config{GatewayID: r.Gateway.GatewayID, Audience: r.Gateway.Audience, PublicKeyFile: "/run/openshell-trust/gateway-public.pem", Activation: &runtimegate.Reference{Path: "/etc/ioc/control/control.json", Epoch: plan.OpenShell.Epoch, Generation: plan.Generation}}
	for _, key := range contract.SortedNames(plan.OpenShell.Sandboxes) {
		w := plan.OpenShell.Sandboxes[key]
		routes := slices.Clone(w.Routes)
		for i := range routes {
			if routes[i].Host == planmodel.OpenShellIngressHost {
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
		policy := planmodel.OpenShellPolicy(routes, w.Telemetry, r.Gateway.Middleware)
		if err := artifactfs.AtomicJSON(filepath.Join(applied, key+".json"), policy, 0644); err != nil {
			return err
		}
	}
	if err := config.Validate(); err != nil {
		return err
	}
	if err := artifactfs.AtomicJSON(filepath.Join(applied, "config.json"), config, 0644); err != nil {
		return err
	}
	for _, name := range append([]string{"config"}, contract.SortedNames(plan.OpenShell.Sandboxes)...) {
		raw, err := os.ReadFile(filepath.Join(applied, name+".json"))
		if err != nil {
			return err
		}
		r.Files[name+".json"] = artifactfs.Digest(raw)
	}
	if err := artifactfs.AtomicJSON(d.OpenShellClient().ReceiptPath(), r, 0600); err != nil {
		return err
	}
	if _, err := d.Execute(ctx, "start UUID-bound OpenShell middleware", 60*time.Second, append(slices.Clone(args), "up", "-d", "--wait", "--wait-timeout", "30", "--no-deps", "--no-build", "--pull", "never", "--force-recreate", d.Setup.GatewayService)...); err != nil {
		return err
	}
	for _, key := range contract.SortedNames(plan.OpenShell.Sandboxes) {
		sandbox := r.Sandboxes[key]
		if err := d.OpenShellClient().InstallPolicy(ctx, r, sandbox.Name, filepath.Join(applied, key+".json")); err != nil {
			return err
		}
	}
	if err := d.waitOpenShellPolicies(ctx, plan, r); err != nil {
		return err
	}
	for _, key := range contract.SortedNames(r.Sandboxes) {
		if _, err := d.VerifyOpenShellContainer(ctx, r.Sandboxes[key].ID, plan.OpenShell.Sandboxes[key].Image); err != nil {
			return err
		}
	}
	if _, err := d.ExecutePlatform(ctx, "start OpenShell service tunnels", 10*time.Second, "exec", "--detach", clientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", d.OpenShellClient().ReceiptPath()); err != nil {
		return err
	}
	groups, err := planmodel.OpenShellStartupGroups(plan.OpenShell.Sandboxes)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(90 * time.Second)
	for _, group := range groups {
		for _, key := range group {
			if _, err := d.OpenShellClient().Command(ctx, r, 10*time.Second, "", false, "sandbox", "exec", r.Sandboxes[key].Name, "--no-tty", "--no-login-shell", "--timeout", "5", "--", "/bin/sh", "-c", `: > "$1"`, "ioc-release", "/tmp/ioc-release-"+plan.Generation); err != nil {
				return err
			}
		}
		// A dependent process is never released before every dependency replica
		// is healthy. Failure leaves the business lease inactive.
		for {
			if err := d.CheckOpenShellProbeGroup(ctx, plan, r, group); err == nil {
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

func (d *DockerRuntime) waitOpenShellPolicies(ctx context.Context, plan planmodel.HTTPPlan, r native.Receipt) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		ready := true
		for _, key := range contract.SortedNames(r.Sandboxes) {
			bound := r.Sandboxes[key]
			status, err := d.OpenShellClient().Get(ctx, r, bound.Name)
			if err != nil {
				return err
			}
			if status.ID != bound.ID || status.Labels[native.OwnerLabel] != d.OpenShellClient().Owner() || status.Labels[native.GenerationLabel] != plan.Generation {
				return errors.New("OpenShell sandbox changed before startup release")
			}
			policy, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation, key+".json"))
			if err != nil {
				return err
			}
			if status.Admission.State != "accepted" || status.PolicySource != "sandbox" || status.Revision == 0 || status.Admission.PolicyVersion != status.Revision || !native.PolicyMatches(policy, status.Policy) {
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

func (d *DockerRuntime) checkOpenShellProbes(ctx context.Context, plan planmodel.HTTPPlan, r native.Receipt) error {
	return d.CheckOpenShellProbeGroup(ctx, plan, r, contract.SortedNames(plan.OpenShell.Sandboxes))
}

func (d *DockerRuntime) CheckOpenShellProbeGroup(ctx context.Context, plan planmodel.HTTPPlan, r native.Receipt, keys []string) error {
	for _, key := range keys {
		w := plan.OpenShell.Sandboxes[key]
		command := slices.Clone(w.Healthcheck[1:])
		// A native exec needs CLI startup, TLS, name resolution and relay setup
		// before the remote probe starts. Keep that overhead outside the probe's
		// five-second budget. Observation must still fit the existing 30-second
		// lease to renew admission; a failed probe never renews it.
		args := []string{"sandbox", "exec", r.Sandboxes[key].Name, "--no-tty", "--no-login-shell", "--timeout", "5", "--"}
		if _, err := d.OpenShellClient().Command(ctx, r, 10*time.Second, "", false, append(args, command...)...); err != nil {
			// ExecutePlatform already redacts process output; retain its safe
			// timeout/cancellation cause and identify the failed workload.
			return fmt.Errorf("OpenShell application readiness failed for %s: %w", key, err)
		}
	}
	return nil
}

func (d *DockerRuntime) VerifyOpenShell(ctx context.Context, plan planmodel.HTTPPlan) (string, error) {
	r, err := d.OpenShellClient().ReadReceipt()
	if err != nil {
		return "", err
	}
	if r.SandboxesRetired || r.Generation != plan.Generation || !reflect.DeepEqual(r.Gateway, plan.OpenShell.Options) || len(r.Sandboxes) != len(plan.OpenShell.Sandboxes) {
		return "", errors.New("OpenShell applied generation mismatch")
	}
	id, ip, err := d.OpenShellClient().Inspect(ctx, r.ClientID)
	if err != nil || id != r.ClientID || ip != r.ClientIP {
		return "", errors.New("OpenShell service tunnel instance changed")
	}
	for name, digest := range r.Files {
		raw, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", r.Generation, name))
		if err != nil || artifactfs.Digest(raw) != digest {
			return "", artifactfs.ErrIntegrity
		}
	}
	if len(r.Files) != len(r.Sandboxes)+1 {
		return "", artifactfs.ErrIntegrity
	}
	all, err := d.OpenShellClient().Inventory(ctx, r)
	if err != nil {
		return "", err
	}
	if len(all) != len(r.Sandboxes) {
		return "", errors.New("unexpected owned OpenShell sandbox inventory")
	}
	physical := []any{r.ClientID, r.ClientIP}
	for _, key := range contract.SortedNames(plan.OpenShell.Sandboxes) {
		want := plan.OpenShell.Sandboxes[key]
		bound, ok := r.Sandboxes[key]
		if !ok || bound.WorkloadRef != want.WorkloadRef || bound.Name != want.Name || bound.Service != want.Service || !native.UUID.MatchString(bound.ID) {
			return "", errors.New("invalid OpenShell UUID binding")
		}
		status, err := d.OpenShellClient().Get(ctx, r, bound.Name)
		if err != nil {
			return "", err
		}
		if status.ID != bound.ID || status.Phase != "Ready" || status.Workspace != "default" || status.Labels[native.OwnerLabel] != d.OpenShellClient().Owner() || status.Labels[native.GenerationLabel] != plan.Generation || status.Labels[native.ServiceLabel] != want.Service || status.MainProcessInstanceID == "" || status.MainProcessStartedAt <= 0 || status.RestartPolicy != "never" || status.PolicySource != "sandbox" || status.Admission.State != "accepted" || status.Revision == 0 || status.Admission.PolicyVersion != status.Revision {
			return "", errors.New("OpenShell sandbox identity, readiness or policy admission mismatch")
		}
		policy, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation, key+".json"))
		if err != nil {
			return "", err
		}
		if !native.PolicyMatches(policy, status.Policy) {
			return "", errors.New("OpenShell active policy differs from generated inspected policy")
		}
		container, err := d.VerifyOpenShellContainer(ctx, bound.ID, want.Image)
		if err != nil {
			return "", err
		}
		physical = append(physical, []any{bound.ID, container, status.MainProcessInstanceID, status.MainProcessStartedAt, status.RestartCount, status.Revision})
	}
	for _, service := range contract.SortedNames(plan.Workloads) {
		raw, err := d.ExecutePlatform(ctx, "check original OpenShell application absent", docker.ReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--filter", "label=com.docker.compose.service="+service, "--format", "{{.ID}}")
		if err != nil {
			return "", err
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			return "", errors.New("unconfined owned original application remains")
		}
	}
	if err := d.checkOpenShellProbes(ctx, plan, r); err != nil {
		return "", err
	}
	if _, err := d.ExecutePlatform(ctx, "qualify OpenShell tunnels", docker.ReadTimeout, "exec", r.ClientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--healthcheck", d.OpenShellClient().ReceiptPath()); err != nil {
		return "", err
	}
	if err := d.VerifyOpenShellMiddleware(ctx, plan); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(physical)
	return artifactfs.Digest(raw), nil
}

func (d *DockerRuntime) VerifyOpenShellContainer(ctx context.Context, uuid, image string) (string, error) {
	raw, err := d.ExecutePlatform(ctx, "locate OpenShell physical sandbox", docker.ReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=openshell.ai/sandbox-id="+uuid, "--filter", "label=openshell.ai/isolation-role=sandbox", "--format", "{{.ID}}")
	if err != nil {
		return "", err
	}
	ids := strings.Fields(string(raw))
	if len(ids) != 1 || !contract.ContainerID.MatchString(ids[0]) {
		return "", errors.New("OpenShell sandbox is not bound to this Docker engine")
	}
	format := `{"id":{{json .Id}},"image":{{json .Image}},"running":{{json .State.Running}},"network":{{json .HostConfig.NetworkMode}},"privileged":{{json .HostConfig.Privileged}},"pid":{{json .HostConfig.PidMode}},"sandbox":{{json (index .Config.Labels "openshell.ai/sandbox-id")}},"started":{{json .State.StartedAt}},"restarts":{{json .RestartCount}},"mounts":[{{range $i,$mount := .Mounts}}{{if $i}},{{end}}{"type":{{json $mount.Type}},"source":{{json $mount.Source}},"target":{{json $mount.Destination}},"rw":{{json $mount.RW}}}{{end}}]}`
	raw, err = d.ExecutePlatform(ctx, "qualify OpenShell physical sandbox", docker.ReadTimeout, "container", "inspect", "--format", format, ids[0])
	if err != nil {
		return "", err
	}
	var observed struct {
		ID, Image, Network, PID, Sandbox, Started string
		Running, Privileged                       bool
		Restarts                                  uint64
		Mounts                                    []observation.Mount
	}
	if native.Decode(raw, &observed) != nil || observed.ID != ids[0] || observed.Image != image || !observed.Running || observed.Privileged || observed.Network != "none" || observed.PID != "" || observed.Sandbox != uuid || observed.Started == "" || observed.Mounts == nil {
		return "", errors.New("OpenShell Docker isolation/image proof failed")
	}
	if err := d.normalizeOpenShellMounts(ctx, observed.Mounts); err != nil {
		return "", err
	}
	targets := map[string]bool{}
	for _, mount := range observed.Mounts {
		if mount.Source == "" || mount.Target == "" || targets[mount.Target] || mount.RW == nil || strings.HasSuffix(mount.Source, "docker.sock") || strings.HasSuffix(mount.Target, "docker.sock") {
			return "", errors.New("OpenShell sandbox has unsafe administrative mount")
		}
		targets[mount.Target] = true
		for _, protected := range []string{d.Setup.OutputDirectory, d.Setup.OpenShell.ConfigDirectory, d.Setup.OpenShell.TLSDirectory, filepath.Dir(d.Setup.OpenShell.PublicKeyFile)} {
			if contract.PathContains(protected, mount.Source) || contract.PathContains(mount.Source, protected) {
				return "", errors.New("OpenShell sandbox exposes installation trust or control state")
			}
		}
	}
	// Docker builds this array from a map; ordering is not an instance change.
	slices.SortFunc(observed.Mounts, func(a, b observation.Mount) int { return strings.Compare(a.Target, b.Target) })
	canonical, err := json.Marshal(observed)
	if err != nil {
		return "", err
	}
	return artifactfs.Digest(canonical), nil
}

func (d *DockerRuntime) VerifyOpenShellMiddleware(ctx context.Context, plan planmodel.HTTPPlan) error {
	args, err := d.composeArgs(d.overridePath(plan), d.replicaComposeFiles(plan)...)
	if err != nil {
		return err
	}
	raw, err := d.Execute(ctx, "locate OpenShell middleware", docker.ReadTimeout, append(args, "ps", "--all", "--quiet", "--no-trunc", d.Setup.GatewayService)...)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(string(raw))
	if !contract.ContainerID.MatchString(id) {
		return errors.New("OpenShell middleware container absent")
	}
	format := `{"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"image":{{json .Image}},"running":{{json .State.Running}},"mounts":[{{range $i,$mount := .Mounts}}{{if $i}},{{end}}{"type":{{json $mount.Type}},"source":{{json $mount.Source}},"target":{{json $mount.Destination}},"rw":{{json $mount.RW}}}{{end}}]}`
	raw, err = d.ExecutePlatform(ctx, "qualify OpenShell middleware", docker.ReadTimeout, "container", "inspect", "--format", format, id)
	if err != nil {
		return err
	}
	var v struct {
		Project, Service, Directory, Image string
		Running                            bool
		Mounts                             []observation.Mount
	}
	if native.Decode(raw, &v) != nil || v.Project != d.Setup.Project || v.Service != d.Setup.GatewayService || v.Directory != d.Setup.ProjectDirectory || v.Image != plan.OpenShell.MiddlewareImage || !v.Running {
		return errors.New("OpenShell middleware physical ownership mismatch")
	}
	if err := d.normalizeOpenShellMounts(ctx, v.Mounts); err != nil {
		return err
	}
	expected := []planmodel.VolumeMount{{Type: "bind", Source: filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation), Target: "/run/openshell", ReadOnly: true}, {Type: "bind", Source: filepath.Join(d.Setup.OutputDirectory, "control"), Target: "/etc/ioc/control", ReadOnly: true}, {Type: "bind", Source: plan.OpenShell.Options.PublicKeyFile, Target: "/run/openshell-trust/gateway-public.pem", ReadOnly: true}, {Type: "bind", Source: plan.OpenShell.Options.TLSDirectory, Target: "/run/openshell-tls", ReadOnly: true}}
	if err := d.verifyMounts(v.Mounts, expected); err != nil {
		return err
	}
	_, err = d.ExecutePlatform(ctx, "probe OpenShell middleware", docker.ReadTimeout, "exec", id, "/ioc-openshell-middleware", "--healthcheck")
	return err
}

func (d *DockerRuntime) normalizeOpenShellMounts(ctx context.Context, mounts []observation.Mount) error {
	daemonOS, err := d.ExecutePlatform(ctx, "identify Docker mount namespace", docker.ReadTimeout, "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return err
	}
	observation.NormalizeDesktopMounts(mounts, strings.TrimSpace(string(daemonOS)) == "Docker Desktop")
	return nil
}

func (d *DockerRuntime) RetireOpenShell(ctx context.Context) error {
	r, err := d.OpenShellClient().ReadReceipt()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.SandboxesRetired {
		return nil
	}
	if err := d.OpenShellClient().Recover(ctx, &r); err != nil {
		return err
	}
	items, err := d.OpenShellClient().Inventory(ctx, r)
	if err != nil {
		return err
	}
	for _, status := range items {
		// Recheck immutable UUID immediately before deleting by its verified name.
		current, err := d.OpenShellClient().Get(ctx, r, status.Name)
		if err != nil || current.ID != status.ID || current.Labels[native.OwnerLabel] != d.OpenShellClient().Owner() {
			return errors.New("OpenShell retirement identity changed")
		}
		if _, err := d.OpenShellClient().Command(ctx, r, 30*time.Second, "", false, "sandbox", "delete", status.Name); err != nil {
			return err
		}
	}
	remaining, err := d.OpenShellClient().Inventory(ctx, r)
	if err != nil {
		return err
	}
	if len(remaining) > 0 {
		return errors.New("OpenShell sandbox retirement still pending")
	}
	// Persist native retirement before stopping its administrative client. A
	// retry after a partial container stop no longer needs that client running.
	r.SandboxesRetired = true
	return artifactfs.AtomicJSON(d.OpenShellClient().ReceiptPath(), r, 0600)
}

func (d *DockerRuntime) ClearRetiredOpenShellReceipt() error {
	r, err := d.OpenShellClient().ReadReceipt()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && !r.SandboxesRetired {
		return errors.New("OpenShell retirement has no confirmed empty native inventory")
	}
	root, err := os.OpenRoot(filepath.Dir(d.OpenShellClient().ReceiptPath()))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(filepath.Base(d.OpenShellClient().ReceiptPath())); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return artifactfs.SyncDirectory(root, ".")
}

func (d *DockerRuntime) removeOpenShellOriginals(ctx context.Context, services []string) error {
	if err := d.stopCompose(ctx, services); err != nil {
		return err
	}
	for _, service := range services {
		raw, err := d.ExecutePlatform(ctx, "list original OpenShell application", docker.ReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--filter", "label=com.docker.compose.service="+service, "--format", "{{.ID}}")
		if err != nil {
			return err
		}
		for _, id := range strings.Fields(string(raw)) {
			if !contract.ContainerID.MatchString(id) {
				return errors.New("invalid original application container")
			}
			metadata, err := d.ExecutePlatform(ctx, "recheck original OpenShell ownership", docker.ReadTimeout, "container", "inspect", "--format", `{"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"running":{{json .State.Running}}}`, id)
			if err != nil {
				return err
			}
			var owner struct {
				Project, Service, Directory, Oneoff string
				Running                             bool
			}
			if native.Decode(metadata, &owner) != nil || owner.Project != d.Setup.Project || owner.Service != service || owner.Directory != d.Setup.ProjectDirectory || !strings.EqualFold(owner.Oneoff, "false") || owner.Running {
				return errors.New("original application ownership changed before removal")
			}
			// stopCompose checked provenance for every selected original. Do not
			// remove volumes or application data when retiring the unconfined copy.
			if _, err := d.ExecutePlatform(ctx, "remove original OpenShell application", 10*time.Second, "container", "rm", id); err != nil {
				return err
			}
		}
	}
	return nil
}
