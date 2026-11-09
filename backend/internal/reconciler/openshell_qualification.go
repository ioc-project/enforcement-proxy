// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

func openShellTrust(o OpenShellOptions) (OpenShellOptions, error) {
	paths := []string{o.PublicKeyFile, filepath.Join(o.TLSDirectory, "tls.crt"), filepath.Join(o.TLSDirectory, "tls.key"), filepath.Join(o.TLSDirectory, "ca.crt"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "tls.crt"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "tls.key"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "ca.crt")}
	digests := map[string]string{}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return o, errors.New("OpenShell installation trust unavailable or unsafe")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return o, errors.New("OpenShell installation trust unavailable")
		}
		digests[path] = materialDigest(raw)
		if filepath.Base(path) == "tls.crt" {
			block, _ := pem.Decode(raw)
			if block == nil {
				return o, errors.New("OpenShell installation certificate invalid")
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
				return o, errors.New("OpenShell installation certificate not valid")
			}
			if o.ExpiresAt.IsZero() || cert.NotAfter.Before(o.ExpiresAt) {
				o.ExpiresAt = cert.NotAfter
			}
		}
	}
	raw, _ := json.Marshal(digests)
	o.TrustDigest = materialDigest(raw)
	return o, nil
}

func (d *DockerRuntime) checkOpenShellProbes(ctx context.Context, plan HTTPPlan, r openShellReceipt) error {
	return d.checkOpenShellProbeGroup(ctx, plan, r, materialSortedNames(plan.OpenShell.Sandboxes))
}

func (d *DockerRuntime) checkOpenShellProbeGroup(ctx context.Context, plan HTTPPlan, r openShellReceipt, keys []string) error {
	for _, key := range keys {
		w := plan.OpenShell.Sandboxes[key]
		command := slices.Clone(w.Healthcheck[1:])
		args := []string{"sandbox", "exec", r.Sandboxes[key].Name, "--no-tty", "--no-login-shell", "--timeout", "2", "--"}
		if _, err := d.openShellCommand(ctx, r, 3*time.Second, "", false, append(args, command...)...); err != nil {
			return errors.New("OpenShell application readiness failed")
		}
	}
	return nil
}

func (d *DockerRuntime) VerifyOpenShell(ctx context.Context, plan HTTPPlan) (string, error) {
	r, err := d.readOpenShellReceipt()
	if err != nil {
		return "", err
	}
	if r.SandboxesRetired || r.Generation != plan.Generation || !reflect.DeepEqual(r.Gateway, plan.OpenShell.Options) || len(r.Sandboxes) != len(plan.OpenShell.Sandboxes) {
		return "", errors.New("OpenShell applied generation mismatch")
	}
	id, ip, err := d.inspectOpenShellClient(ctx, r.ClientID)
	if err != nil || id != r.ClientID || ip != r.ClientIP {
		return "", errors.New("OpenShell service tunnel instance changed")
	}
	for name, digest := range r.Files {
		raw, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", r.Generation, name))
		if err != nil || materialDigest(raw) != digest {
			return "", errMaterialIntegrity
		}
	}
	if len(r.Files) != len(r.Sandboxes)+1 {
		return "", errMaterialIntegrity
	}
	all, err := d.openShellInventory(ctx, r)
	if err != nil {
		return "", err
	}
	if len(all) != len(r.Sandboxes) {
		return "", errors.New("unexpected owned OpenShell sandbox inventory")
	}
	physical := []any{r.ClientID, r.ClientIP}
	for _, key := range materialSortedNames(plan.OpenShell.Sandboxes) {
		want := plan.OpenShell.Sandboxes[key]
		bound, ok := r.Sandboxes[key]
		if !ok || bound.WorkloadRef != want.WorkloadRef || bound.Name != want.Name || bound.Service != want.Service || !openShellUUID.MatchString(bound.ID) {
			return "", errors.New("invalid OpenShell UUID binding")
		}
		status, err := d.openShellGet(ctx, r, bound.Name)
		if err != nil {
			return "", err
		}
		if status.ID != bound.ID || status.Phase != "Ready" || status.Workspace != "default" || status.Labels[openShellOwnerLabel] != d.openShellOwner() || status.Labels[openShellGenerationLabel] != plan.Generation || status.Labels[openShellServiceLabel] != want.Service || status.MainProcessInstanceID == "" || status.MainProcessStartedAt <= 0 || status.RestartPolicy != "never" || status.PolicySource != "sandbox" || status.Admission.State != "accepted" || status.Revision == 0 || status.Admission.PolicyVersion != status.Revision {
			return "", errors.New("OpenShell sandbox identity, readiness or policy admission mismatch")
		}
		policy, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation, key+".json"))
		if err != nil {
			return "", err
		}
		if !openShellPolicyMatches(policy, status.Policy) {
			return "", errors.New("OpenShell active policy differs from generated inspected policy")
		}
		container, err := d.verifyOpenShellContainer(ctx, bound.ID, want.Image)
		if err != nil {
			return "", err
		}
		physical = append(physical, []any{bound.ID, container, status.MainProcessInstanceID, status.MainProcessStartedAt, status.RestartCount, status.Revision})
	}
	for _, service := range materialSortedNames(plan.Workloads) {
		raw, err := d.executePlatform(ctx, "check original OpenShell application absent", dockerReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--filter", "label=com.docker.compose.service="+service, "--format", "{{.ID}}")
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
	if _, err := d.executePlatform(ctx, "qualify OpenShell tunnels", dockerReadTimeout, "exec", r.ClientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--healthcheck", d.openShellReceiptPath()); err != nil {
		return "", err
	}
	if err := d.verifyOpenShellMiddleware(ctx, plan); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(physical)
	return materialDigest(raw), nil
}

func (d *DockerRuntime) verifyOpenShellContainer(ctx context.Context, uuid, image string) (string, error) {
	raw, err := d.executePlatform(ctx, "locate OpenShell physical sandbox", dockerReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=openshell.ai/sandbox-id="+uuid, "--filter", "label=openshell.ai/isolation-role=sandbox", "--format", "{{.ID}}")
	if err != nil {
		return "", err
	}
	ids := strings.Fields(string(raw))
	if len(ids) != 1 || !dockerContainerID.MatchString(ids[0]) {
		return "", errors.New("OpenShell sandbox is not bound to this Docker engine")
	}
	format := `{"id":{{json .Id}},"image":{{json .Image}},"running":{{json .State.Running}},"network":{{json .HostConfig.NetworkMode}},"privileged":{{json .HostConfig.Privileged}},"pid":{{json .HostConfig.PidMode}},"sandbox":{{json (index .Config.Labels "openshell.ai/sandbox-id")}},"started":{{json .State.StartedAt}},"restarts":{{json .RestartCount}},"mounts":[{{range $i,$mount := .Mounts}}{{if $i}},{{end}}{"type":{{json $mount.Type}},"source":{{json $mount.Source}},"target":{{json $mount.Destination}},"rw":{{json $mount.RW}}}{{end}}]}`
	raw, err = d.executePlatform(ctx, "qualify OpenShell physical sandbox", dockerReadTimeout, "container", "inspect", "--format", format, ids[0])
	if err != nil {
		return "", err
	}
	var observed struct {
		ID, Image, Network, PID, Sandbox, Started string
		Running, Privileged                       bool
		Restarts                                  uint64
		Mounts                                    []runtimeMount
	}
	if decodeOpenShell(raw, &observed) != nil || observed.ID != ids[0] || observed.Image != image || !observed.Running || observed.Privileged || observed.Network != "none" || observed.PID != "" || observed.Sandbox != uuid || observed.Started == "" || observed.Mounts == nil {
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
			if runtimePathContains(protected, mount.Source) || runtimePathContains(mount.Source, protected) {
				return "", errors.New("OpenShell sandbox exposes installation trust or control state")
			}
		}
	}
	// Docker builds this array from a map; ordering is not an instance change.
	slices.SortFunc(observed.Mounts, func(a, b runtimeMount) int { return strings.Compare(a.Target, b.Target) })
	canonical, err := json.Marshal(observed)
	if err != nil {
		return "", err
	}
	return materialDigest(canonical), nil
}

func (d *DockerRuntime) verifyOpenShellMiddleware(ctx context.Context, plan HTTPPlan) error {
	args, err := d.composeArgs(d.overridePath(plan))
	if err != nil {
		return err
	}
	raw, err := d.execute(ctx, "locate OpenShell middleware", dockerReadTimeout, append(args, "ps", "--all", "--quiet", "--no-trunc", d.Setup.GatewayService)...)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(string(raw))
	if !dockerContainerID.MatchString(id) {
		return errors.New("OpenShell middleware container absent")
	}
	format := `{"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"image":{{json .Image}},"running":{{json .State.Running}},"mounts":[{{range $i,$mount := .Mounts}}{{if $i}},{{end}}{"type":{{json $mount.Type}},"source":{{json $mount.Source}},"target":{{json $mount.Destination}},"rw":{{json $mount.RW}}}{{end}}]}`
	raw, err = d.executePlatform(ctx, "qualify OpenShell middleware", dockerReadTimeout, "container", "inspect", "--format", format, id)
	if err != nil {
		return err
	}
	var v struct {
		Project, Service, Directory, Image string
		Running                            bool
		Mounts                             []runtimeMount
	}
	if decodeOpenShell(raw, &v) != nil || v.Project != d.Setup.Project || v.Service != d.Setup.GatewayService || v.Directory != d.Setup.ProjectDirectory || v.Image != plan.OpenShell.MiddlewareImage || !v.Running {
		return errors.New("OpenShell middleware physical ownership mismatch")
	}
	if err := d.normalizeOpenShellMounts(ctx, v.Mounts); err != nil {
		return err
	}
	expected := []VolumeMount{{"bind", filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation), "/run/openshell", true}, {"bind", filepath.Join(d.Setup.OutputDirectory, "control"), "/etc/ioc/control", true}, {"bind", plan.OpenShell.Options.PublicKeyFile, "/run/openshell-trust/gateway-public.pem", true}, {"bind", plan.OpenShell.Options.TLSDirectory, "/run/openshell-tls", true}}
	if err := d.verifyMounts(v.Mounts, expected); err != nil {
		return err
	}
	_, err = d.executePlatform(ctx, "probe OpenShell middleware", dockerReadTimeout, "exec", id, "/ioc-openshell-middleware", "--healthcheck")
	return err
}

func (d *DockerRuntime) normalizeOpenShellMounts(ctx context.Context, mounts []runtimeMount) error {
	daemonOS, err := d.executePlatform(ctx, "identify Docker mount namespace", dockerReadTimeout, "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return err
	}
	normalizeDesktopMounts(mounts, strings.TrimSpace(string(daemonOS)) == "Docker Desktop")
	return nil
}

// Upstream canonical serialization adds default fields. Compare generated
// values recursively, while forbidding additional network grants/stages/rules.
func openShellPolicyMatches(expected, actual []byte) bool {
	var want, got map[string]any
	if decodeOpenShell(expected, &want) != nil || decodeOpenShell(actual, &got) != nil {
		return false
	}
	var matches func(any, any) bool
	matches = func(a, b any) bool {
		switch x := a.(type) {
		case map[string]any:
			if b == nil && len(x) == 0 {
				return true
			}
			y, ok := b.(map[string]any)
			if !ok {
				return false
			}
			for key, extra := range y {
				if _, exists := x[key]; exists {
					continue
				}
				switch value := extra.(type) {
				case nil:
				case string:
					if value != "" {
						return false
					}
				case bool:
					if value {
						return false
					}
				case float64:
					if value != 0 {
						return false
					}
				case []any:
					if len(value) != 0 {
						return false
					}
				case map[string]any:
					if len(value) != 0 {
						return false
					}
				default:
					return false
				}
			}
			for key, value := range x {
				if !matches(value, y[key]) {
					return false
				}
				if (key == "network_policies" || key == "network_middlewares") && len(value.(map[string]any)) > 0 {
					m, ok := y[key].(map[string]any)
					if !ok || len(m) != len(value.(map[string]any)) {
						return false
					}
				}
			}
			return true
		case []any:
			y, ok := b.([]any)
			if !ok || len(x) != len(y) {
				return false
			}
			for i := range x {
				if !matches(x[i], y[i]) {
					return false
				}
			}
			return true
		default:
			return reflect.DeepEqual(a, b)
		}
	}
	return matches(want, got)
}
