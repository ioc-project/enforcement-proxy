// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/observation"
)

func (d *DockerRuntime) VerifySHADi(ctx context.Context, plan planmodel.HTTPPlan) (string, error) {
	if plan.SHADi == nil {
		return "", errors.New("SHADi generation is required")
	}
	return d.verifyApplied(ctx, plan)
}
func (d *DockerRuntime) verifySHADiContainer(item observation.Inspection, plan planmodel.HTTPPlan) error {
	configFiles := []string{}
	for _, file := range d.Setup.Files {
		configFiles = append(configFiles, d.resolvePath(file))
	}
	configFiles = append(configFiles, d.overridePath(plan))
	if item.Project != d.Setup.Project || item.WorkingDir != d.Setup.ProjectDirectory || !slices.Equal(strings.Split(item.ConfigFiles, ","), configFiles) || !strings.EqualFold(item.Oneoff, "false") {
		return errors.New("SHADi container ownership or applied generation differs")
	}
	if item.State != "running" || item.Running == nil || !*item.Running || item.Health != "healthy" || item.Errored == nil || *item.Errored || item.StartedAt.IsZero() || item.RestartCount < 0 || item.NetworkMode == "" || item.Networks == nil {
		return errors.New("SHADi component is not running and healthy")
	}
	if err := runtimeValidateNetworks(item.Networks); err != nil {
		return err
	}
	want := plan.Workloads[item.Service]
	var startup *planmodel.DockerStartupFence
	if plan.Replicas != nil {
		if fence, ok := plan.Replicas.Startup[item.Service]; ok {
			startup = &fence
		}
	}
	qualifiedProcess := func(binary string) bool {
		if startup != nil {
			return len(startup.Argv) == 1 && filepath.Base(startup.Argv[0]) == binary && item.Path == "/bin/sh" && slices.Equal(item.Args, []string{"/ioc-startup/start.sh"})
		}
		return shadiRuntimeProcess(item.Path, item.Args, binary)
	}

	if item.Service == d.Setup.GatewayService {
		want = plan.SHADi.Verifier
		if !qualifiedProcess("ioc-shadi-verifier") {
			return errors.New("SHADi verifier process differs from qualified integration")
		}
	} else if h, ok := plan.SHADi.Hosts[item.Service]; ok {
		binary := "ioc-shadi-host"
		if h.Role == "client" || h.Role == "server" {
			binary = "ioc-slim-mcp-host"
		}
		if !qualifiedProcess(binary) {
			return errors.New("SHADi trusted-host process differs from qualified integration")
		}
	}
	env := map[string]string{}
	for _, raw := range item.Environment {
		key, value, ok := strings.Cut(raw, "=")
		if !ok || env[key] != "" {
			return errors.New("invalid selected SHADi environment")
		}
		env[key] = value
	}
	for key, value := range want.Environment {
		if env[key] != value {
			return errors.New("SHADi runtime setting differs from generation")
		}
	}
	if startup != nil {
		want.Volumes = append(slices.Clone(want.Volumes), planmodel.VolumeMount{Type: "bind", Source: startup.ScriptPath, Target: "/ioc-startup/start.sh", ReadOnly: true}, planmodel.VolumeMount{Type: "bind", Source: startup.ControlDirectory, Target: "/etc/ioc/startup", ReadOnly: true})
	}
	protected := []planmodel.VolumeMount{}
	for _, mount := range want.Volumes {
		if mount.Target == "/credentials" || mount.Target == "/etc/ioc/control" || mount.Target == "/ioc-startup/start.sh" || mount.Target == "/etc/ioc/startup" {
			protected = append(protected, mount)
		}
	}
	if err := d.verifyMounts(item.Mounts, protected); err != nil {
		return err
	}
	// The private socket is the app-to-host steering boundary. Check its actual
	// named volume and write access rather than accepting a desired mount alone.
	for _, mount := range want.Volumes {
		if mount.Target != "/run/host" && mount.Target != "/run/mcp" {
			continue
		}
		found := false
		for _, actual := range item.Mounts {
			if actual.Target == mount.Target {
				found = actual.Type == "volume" && actual.RW != nil && *actual.RW && (actual.Source == mount.Source || strings.Contains(actual.Source, "/"+d.Setup.Project+"_"+mount.Source+"/"))
			}
		}
		if !found {
			return errors.New("SHADi private IPC steering differs from generation")
		}
	}
	return nil
}
func shadiRuntimeProcess(path string, args []string, binary string) bool {
	return filepath.Base(path) == binary && len(args) == 0
}
