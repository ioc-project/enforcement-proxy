// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	dockerruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime"
	runtimeinput "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/input"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/observation"
)

func runtimeFixture(t *testing.T) (dockerruntime.DockerRuntime, planmodel.HTTPPlan, []map[string]any) {
	t.Helper()
	plan, opts := materializeFixture(t)
	setup := configuration.DockerSetup{Bootstrap: "posix", Version: 1, Adapter: "envoy", Installation: opts.Installation, Project: "sample", ProjectDirectory: opts.OutputDirectory, Files: []string{filepath.Join(opts.OutputDirectory, "compose.yaml")}, OutputDirectory: opts.OutputDirectory, GatewayService: "gateway", GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort}
	override := filepath.Join(opts.OutputDirectory, "generations", plan.Generation, "compose.override.json")
	services := []string{"gateway"}
	for service := range plan.Workloads {
		services = append(services, service)
	}
	slices.Sort(services)
	var inspections []map[string]any
	for i, service := range services {
		var env []string
		var mounts []map[string]any
		for key, value := range plan.Workloads[service].Environment {
			env = append(env, key+"="+value)
		}
		for _, mount := range plan.Workloads[service].Volumes {
			mounts = append(mounts, map[string]any{"type": mount.Type, "source": mount.Source, "target": mount.Target, "rw": !mount.ReadOnly})
		}
		path := ""
		args := []string{}
		if service == "gateway" {
			path = "/usr/local/bin/envoy"
			args = []string{"-c", "/etc/envoy/envoy.yaml", "--concurrency", "2"}
			mounts = []map[string]any{{"type": "bind", "source": filepath.Join(opts.OutputDirectory, "generations", plan.Generation, "envoy"), "target": "/etc/envoy", "rw": false}, {"type": "bind", "source": filepath.Join(opts.OutputDirectory, "control"), "target": "/etc/ioc/control", "rw": false}}
		}
		inspections = append(inspections, map[string]any{"id": fmt.Sprintf("%064x", i+1), "project": "sample", "service": service, "working_dir": opts.OutputDirectory, "config_files": setup.Files[0] + "," + override, "oneoff": "False", "state": "running", "running": true, "health": "healthy", "errored": false, "started_at": "2026-10-30T12:00:00Z", "restart_count": 0, "network_mode": "sample_default", "pid_mode": "", "networks": []map[string]any{{"name": "sample_default", "network_id": "network-1", "endpoint_id": service, "ip_address": fmt.Sprintf("172.30.0.%d", i+2), "global_ipv6_address": "", "aliases": []string{service}}}, "environment": env, "mounts": mounts, "path": path, "args": args})
	}
	runtime := dockerruntime.DockerRuntime{Setup: setup}
	runtime.Executor = runtimeInspector(inspections)
	return runtime, plan, inspections
}

func runtimeInspector(items []map[string]any) dockerruntime.Executor {
	return func(ctx context.Context, command docker.Command) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			return nil, errors.New("missing command deadline")
		}
		if len(command.Args) > 0 && command.Args[0] == "info" {
			return []byte("Linux"), nil
		}
		if slices.Contains(command.Args, "ps") {
			var ids []string
			for _, item := range items {
				ids = append(ids, item["id"].(string))
			}
			return []byte(strings.Join(ids, "\n")), nil
		}
		if len(command.Args) > 1 && command.Args[0] == "container" && command.Args[1] == "inspect" {
			var output []byte
			for _, item := range items {
				raw, err := json.Marshal(item)
				if err != nil {
					return nil, err
				}
				output = append(output, append(raw, '\n')...)
			}
			return output, nil
		}
		return nil, errors.New("unexpected command")
	}
}

func TestDockerRuntimeDesktopMountTranslationRequiresDesktopDaemon(t *testing.T) {
	runtime, plan, items := runtimeFixture(t)
	for _, item := range items {
		for _, mount := range item["mounts"].([]map[string]any) {
			mount["source"] = "/host_mnt" + mount["source"].(string)
		}
	}
	runtime.Executor = runtimeInspector(items)
	if _, err := runtime.Verify(context.Background(), plan); err == nil {
		t.Fatal("Linux accepted a different host mount")
	}
	delegate := runtime.Executor
	runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
		if cmd.Args[0] == "info" {
			return []byte("Docker Desktop\n"), nil
		}
		return delegate(ctx, cmd)
	}
	if _, err := runtime.Verify(context.Background(), plan); err != nil {
		t.Fatalf("Desktop VM mount mapping rejected: %v", err)
	}
}

func TestDockerRuntimeModelFiltersSecretsButHashesWholeConfiguration(t *testing.T) {
	runtime, _, _ := runtimeFixture(t)
	raw := []byte(`{"name":"sample","services":{"worker":{"environment":{"MAS_ID":"mas","MCP_SERVER_URL":"http://toolbox:8000/mcp","API_KEY":"secret-value"},"network_mode":"service:anchor","image":"one"}}}`)
	pathsRaw := []byte(`{"name":"sample","services":{"worker":{"env_file":[{"path":"/owner/private.env","required":true}],"volumes":[{"type":"bind","source":"/owner/runtime","target":"/runtime","read_only":true}]}}}`)
	runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
		if cmd.Directory != runtime.Setup.ProjectDirectory || !slices.Contains(cmd.Args, "--format") || !slices.Contains(cmd.Args, "json") {
			t.Fatal("unscoped model command")
		}
		if slices.Contains(cmd.Args, "--no-env-resolution") {
			return pathsRaw, nil
		}
		return raw, nil
	}
	model, fingerprint, err := runtime.Model(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(append(slices.Clone(raw), pathsRaw...))
	if fingerprint != fmt.Sprintf("%x", sum) {
		t.Fatal("drift fingerprint does not cover whole normalized config")
	}
	if !model.Services["worker"].NativePathsResolved || len(model.Services["worker"].EnvFiles) != 1 || len(model.Services["worker"].NativeVolumes) != 1 {
		t.Fatal("native path references were not retained")
	}
	if _, ok := model.Services["worker"].Environment["API_KEY"]; ok {
		t.Fatal("unrelated secret retained in model")
	}
	if model.Services["worker"].Environment["MCP_SERVER_URL"] != "http://toolbox:8000/mcp" || model.Services["worker"].NetworkMode != "service:anchor" {
		t.Fatal("needed discovery input dropped")
	}
	raw = bytes.ReplaceAll(raw, []byte("secret-value"), []byte("changed-secret"))
	_, next, err := runtime.Model(context.Background())
	if err != nil || next == fingerprint {
		t.Fatal("secret rotation did not trigger conservative drift")
	}
	pathsRaw = bytes.ReplaceAll(pathsRaw, []byte("/owner/private.env"), []byte("/owner/changed.env"))
	_, moved, err := runtime.Model(context.Background())
	if err != nil || moved == next {
		t.Fatal("native env-file reference drift did not change desired input")
	}
}

func TestDockerRuntimeApplyStopsBeforeScopedRecreation(t *testing.T) {
	runtime, plan, _ := runtimeFixture(t)
	runtime.Setup.Environment = map[string]string{"RUNTIME_PROFILE": "envoy"}
	runtime.Setup.EnvFiles = []string{"runtime.env"}
	var commands []docker.Command
	runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 211*time.Second {
			t.Fatal("unbounded mutation")
		}
		commands = append(commands, cmd)
		if len(cmd.Args) > 1 && cmd.Args[0] == "container" && cmd.Args[1] == "ls" {
			return json.Marshal(map[string]string{"id": strings.Repeat("a", 64), "service": "retired", "working_dir": runtime.Setup.ProjectDirectory, "oneoff": "False"})
		}
		return nil, nil
	}
	override := filepath.Join(runtime.Setup.OutputDirectory, "generations", plan.Generation, "compose.override.json")
	if err := runtime.Apply(context.Background(), plan, override, []string{"retired", "retired"}); err != nil {
		t.Fatal(err)
	}
	if len(commands) != 3 {
		t.Fatalf("commands=%d", len(commands))
	}
	stop, up := commands[1], commands[2]
	stopIndex, upIndex := slices.Index(stop.Args, "stop"), slices.Index(up.Args, "up")
	if stopIndex < 0 || upIndex < 0 || !reflect.DeepEqual(stop.Args[stopIndex+1:], []string{"--time", "10", strings.Repeat("a", 64)}) {
		t.Fatalf("bad scoped stop: %v", stop.Args)
	}
	want := []string{"-d", "--force-recreate", "--wait", "--wait-timeout", "180", "gateway", "coordinator", "toolbox", "worker"}
	if !reflect.DeepEqual(up.Args[upIndex+1:], want) || slices.Contains(up.Args, "--no-deps") || !slices.Contains(up.Args, override) {
		t.Fatalf("bad apply: %v", up.Args)
	}
	if !slices.Contains(up.Environment, "RUNTIME_PROFILE=envoy") || !slices.Contains(up.Args, filepath.Join(runtime.Setup.ProjectDirectory, "runtime.env")) {
		t.Fatal("installation inputs missing")
	}
}

func TestDockerRuntimeFailedStopPreventsApplyAndRedactsCommandErrors(t *testing.T) {
	runtime, plan, _ := runtimeFixture(t)
	calls := 0
	runtime.Executor = func(context.Context, docker.Command) ([]byte, error) {
		calls++
		return []byte("secret-output"), errors.New("API_KEY=secret-value")
	}
	override := filepath.Join(runtime.Setup.OutputDirectory, "generations", plan.Generation, "compose.override.json")
	err := runtime.Apply(context.Background(), plan, override, nil)
	if err == nil || calls != 1 || strings.Contains(err.Error(), "secret") {
		t.Fatal("failed stop applied changes or leaked command diagnostics")
	}
	runtime.Executor = func(context.Context, docker.Command) ([]byte, error) { return []byte("secret-invalid-json"), nil }
	if _, _, err := runtime.Model(context.Background()); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("model leaked raw configuration")
	}
	calls = 0
	runtime.Executor = func(context.Context, docker.Command) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []byte("secret-output"), errors.New("secret-process-error")
	}
	if err := runtime.Apply(context.Background(), plan, override, nil); err == nil || calls != 2 || strings.Contains(err.Error(), "secret") {
		t.Fatal("failed recreation was retried, accepted or leaked diagnostics")
	}
}

func TestDockerRuntimeVerifyRequiresExactHealthyAppliedWorkloads(t *testing.T) {
	for _, mutation := range []string{"valid", "missing", "duplicate service", "duplicate id", "unhealthy", "no healthcheck", "not running", "wrong project", "wrong identity", "duplicate identity", "wrong mount", "writable mount", "nested mount", "wrong config provenance", "wrong gateway command", "wrong config path", "additional config override", "missing started time"} {
		t.Run(mutation, func(t *testing.T) {
			runtime, plan, items := runtimeFixture(t)
			var worker, gateway map[string]any
			for _, item := range items {
				if item["service"] == "worker" {
					worker = item
				}
				if item["service"] == "gateway" {
					gateway = item
				}
			}
			switch mutation {
			case "missing":
				items = items[:len(items)-1]
			case "duplicate service":
				items = append(items, copyRuntimeItem(worker))
				items[len(items)-1]["id"] = strings.Repeat("f", 64)
			case "duplicate id":
				items = append(items, copyRuntimeItem(worker))
			case "unhealthy":
				worker["health"] = "unhealthy"
			case "no healthcheck":
				worker["health"] = ""
			case "not running":
				worker["running"] = false
			case "wrong project":
				worker["project"] = "other"
			case "wrong identity":
				worker["environment"] = []string{"MAS_ID=attacker"}
			case "duplicate identity":
				worker["environment"] = append(worker["environment"].([]string), "MAS_ID=attacker")
			case "wrong mount":
				worker["mounts"].([]map[string]any)[0]["source"] = "/uncontrolled"
			case "writable mount":
				worker["mounts"].([]map[string]any)[0]["rw"] = true
			case "nested mount":
				worker["mounts"] = append(worker["mounts"].([]map[string]any), map[string]any{"type": "bind", "source": "/uncontrolled", "target": "/credentials/client.key", "rw": false})
			case "wrong config provenance":
				worker["config_files"] = "/other.yaml"
			case "wrong gateway command":
				gateway["path"] = "/bin/sh"
			case "wrong config path":
				gateway["args"] = []string{"-c", "/other/envoy.yaml"}
			case "additional config override":
				gateway["args"] = []string{"-c", "/etc/envoy/envoy.yaml", "--config-yaml", "static_resources: {}"}
			case "missing started time":
				worker["started_at"] = ""
			}
			runtime.Executor = runtimeInspector(items)
			fingerprint, err := runtime.Verify(context.Background(), plan)
			if mutation == "valid" {
				if err != nil || len(fingerprint) != 64 {
					t.Fatalf("valid runtime rejected: %v", err)
				}
			} else if err == nil {
				t.Fatal("ineligible runtime qualified")
			}
		})
	}
}

func copyRuntimeItem(item map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range item {
		out[k] = v
	}
	return out
}

func TestDockerRuntimeFingerprintDetectsPhysicalRecreationAndNetworkChange(t *testing.T) {
	for _, field := range []string{"id", "started_at", "restart_count", "network"} {
		t.Run(field, func(t *testing.T) {
			runtime, plan, items := runtimeFixture(t)
			before, err := runtime.Verify(context.Background(), plan)
			if err != nil {
				t.Fatal(err)
			}
			switch field {
			case "id":
				items[0]["id"] = strings.Repeat("e", 64)
			case "started_at":
				items[0]["started_at"] = "2026-10-30T13:00:00Z"
			case "restart_count":
				items[0]["restart_count"] = 1
			case "network":
				items[0]["networks"].([]map[string]any)[0]["ip_address"] = "172.30.0.55"
			}
			after, err := runtime.Verify(context.Background(), plan)
			if err != nil || before == after {
				t.Fatal("physical change not detected")
			}
		})
	}
}

func TestDockerRuntimeInspectRequestsOnlySelectedEnvironmentKeys(t *testing.T) {
	runtime, plan, items := runtimeFixture(t)
	delegate := runtimeInspector(items)
	runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
		if index := slices.Index(cmd.Args, "--format"); index >= 0 && cmd.Args[0] == "container" {
			format := cmd.Args[index+1]
			if strings.Contains(format, "json .Config.Env") || strings.Contains(format, "API_KEY") || !strings.Contains(format, `"MAS_ID"`) {
				t.Fatal("inspect requested unrestricted environment")
			}
		}
		return delegate(ctx, cmd)
	}
	if _, err := runtime.Verify(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
}

func TestDockerRuntimeStopNeverStopsEntireProject(t *testing.T) {
	runtime, _, _ := runtimeFixture(t)
	calls := 0
	runtime.Executor = func(context.Context, docker.Command) ([]byte, error) { calls++; return nil, nil }
	if err := runtime.Stop(context.Background(), nil); err != nil || calls != 0 {
		t.Fatal("empty selection stopped project")
	}
	if err := runtime.Stop(context.Background(), []string{"--all"}); err == nil || calls != 0 {
		t.Fatal("option-like service admitted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runtime.Stop(ctx, []string{"worker"}); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatal("canceled command executed")
	}
}

func TestDockerRuntimeRejectsOversizedCommandOutput(t *testing.T) {
	runtime, _, _ := runtimeFixture(t)
	runtime.Executor = func(context.Context, docker.Command) ([]byte, error) {
		return make([]byte, docker.MaxOutput+1), nil
	}
	if _, _, err := runtime.Model(context.Background()); err == nil {
		t.Fatal("unbounded output accepted")
	}
}

func TestDockerRuntimeInspectTemplateFiltersActualOutput(t *testing.T) {
	format, err := template.New("inspect").Option("missingkey=error").Funcs(template.FuncMap{"json": func(value any) string { raw, _ := json.Marshal(value); return string(raw) }, "split": strings.Split}).Parse(observation.InspectFormat("gateway"))
	if err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"Image": "sha256:" + strings.Repeat("b", 64), "Id": strings.Repeat("a", 64), "Config": map[string]any{"Labels": map[string]string{"com.docker.compose.project": "sample", "com.docker.compose.service": "worker"}, "Env": []string{"API_KEY=super-secret-value", "MAS_ID=canonical-mas", "AGENT_ID=canonical-agent"}}, "State": map[string]any{"Status": "running", "Running": true, "Health": map[string]string{"Status": "healthy"}, "Error": "secret-error", "StartedAt": "2026-10-30T12:00:00Z"}, "RestartCount": 0, "HostConfig": map[string]any{"Sysctls": map[string]string{}, "Privileged": false, "CapAdd": []string{}, "CapDrop": []string{}, "SecurityOpt": []string{}, "IpcMode": "private", "Devices": []any{}, "NetworkMode": "default", "PidMode": "", "Tmpfs": map[string]string{}}, "NetworkSettings": map[string]any{"Networks": map[string]any{}}, "Mounts": []any{}, "Path": "application", "Args": []string{"--token", "secret-argument"}}
	var output bytes.Buffer
	if err := format.Execute(&output, input); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "secret") || strings.Contains(output.String(), "API_KEY") {
		t.Fatal("inspect emitted unrelated sensitive fields")
	}
	var item observation.Inspection
	if err := json.Unmarshal(output.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(item.Environment, []string{"MAS_ID=canonical-mas", "AGENT_ID=canonical-agent"}) || len(item.Args) != 0 || item.Path != "" {
		t.Fatal("inspect discarded needed identity or emitted application command")
	}
	host := input["HostConfig"].(map[string]any)
	delete(host, "Sysctls")
	delete(host, "Devices")
	delete(host, "Tmpfs")
	delete(input["State"].(map[string]any), "Health")
	output.Reset()
	if err := format.Execute(&output, input); err != nil {
		t.Fatalf("container without healthcheck, sysctls, devices or tmpfs broke runtime projection: %v", err)
	}
	if err := json.Unmarshal(output.Bytes(), &item); err != nil || item.Health != "" {
		t.Fatalf("absent healthcheck did not reach runtime qualification as empty health: %v", err)
	}
}

func TestDockerRuntimeTracksSharedNetworkNamespaceOwnerWithoutEnvironment(t *testing.T) {
	runtime, plan, items := runtimeFixture(t)
	ownerID := strings.Repeat("f", 64)
	for _, item := range items {
		if item["service"] == "gateway" {
			item["network_mode"] = "container:" + ownerID
			item["networks"] = []docker.Network{}
		}
	}
	owner := map[string]any{"id": ownerID, "project": "sample", "service": "anchor", "working_dir": runtime.Setup.ProjectDirectory, "oneoff": "False", "state": "running", "running": true, "errored": false, "started_at": "2026-10-30T12:00:00Z", "restart_count": 0, "network_mode": "sample_default", "networks": []map[string]any{{"name": "sample_default", "network_id": "network-1", "endpoint_id": "anchor", "ip_address": "172.30.0.99"}}}
	delegate := runtimeInspector(items)
	ownerReads := 0
	runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
		if cmd.Args[len(cmd.Args)-1] == ownerID {
			ownerReads++
			if strings.Contains(strings.Join(cmd.Args, " "), ".Config.Env") {
				t.Fatal("namespace owner environment requested")
			}
			return json.Marshal(owner)
		}
		return delegate(ctx, cmd)
	}
	before, err := runtime.Verify(context.Background(), plan)
	if err != nil {
		t.Fatal(err)
	}
	owner["networks"].([]map[string]any)[0]["ip_address"] = "172.30.0.100"
	after, err := runtime.Verify(context.Background(), plan)
	if err != nil || ownerReads != 2 || before == after {
		t.Fatal("shared namespace topology was not qualified")
	}
	owner["project"] = "other"
	if _, err := runtime.Verify(context.Background(), plan); err == nil {
		t.Fatal("namespace owner outside scope accepted")
	}
}

func TestDockerModelSelectsItsAdapterProfileWithoutExternalComposeFlags(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("offline Docker Compose CLI unavailable")
	}
	directory := t.TempDir()
	file := filepath.Join(directory, "compose.yaml")
	raw := []byte("services:\n  application:\n    image: application:selected\n  envoy:\n    image: envoy:selected\n    profiles: [envoy]\n  middleware:\n    image: openshell:selected\n    profiles: [openshell]\n  controller:\n    image: controller:selected\n    profiles: [controller]\n")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, adapter := range []string{"envoy", "openshell"} {
		runtime := dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Adapter: adapter, Project: "profile-check", ProjectDirectory: directory, Files: []string{file}, Environment: map[string]string{"COMPOSE_PROFILES": ""}}}
		model, _, err := runtime.Model(t.Context())
		// A cold Compose CLI can exceed the production read deadline on shared runners.
		// Retry the read-only profile check once, leaving all other failures visible.
		if errors.Is(err, context.DeadlineExceeded) && t.Context().Err() == nil {
			t.Logf("retrying %s Compose profile after timeout: %v", adapter, err)
			model, _, err = runtime.Model(t.Context())
		}
		if err != nil {
			t.Fatal(err)
		}
		target, other := "envoy", "middleware"
		if adapter == "openshell" {
			target, other = other, target
		}
		if _, ok := model.Services[target]; !ok {
			t.Fatalf("selected component %s absent", target)
		}
		if _, ok := model.Services[other]; ok {
			t.Fatal("other adapter profile activated")
		}
		if _, ok := model.Services["controller"]; ok {
			t.Fatal("controller profile leaked into adopted model")
		}
	}
}

func TestImageStartupMetadataIsRealScopedAndDoesNotFreezeSecrets(t *testing.T) {
	ids, model, _ := httpFixture(t)
	for name, value := range model.Services {
		value.Image = "selected-image"
		model.Services[name] = value
	}
	value := model.Services["coordinator"]
	value.Entrypoint = []string{}
	value.Command = []string{"explicit-command"}
	model.Services["coordinator"] = value
	custom := model.Services["toolbox"]
	custom.Entrypoint = []string{"custom-entrypoint"}
	model.Services["toolbox"] = custom
	runtime := dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Project: "sample", GatewayService: "gateway", ProjectDirectory: t.TempDir()}}
	runtime.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
		if strings.Contains(strings.Join(command.Args, " "), ".Config.Env") {
			t.Fatal("image secrets requested")
		}
		if command.Args[0] != "image" || command.Args[len(command.Args)-1] != "selected-image" {
			t.Fatal("unscoped image selection")
		}
		return json.Marshal(map[string]any{"id": "sha256:" + strings.Repeat("a", 64), "entrypoint": []string{"image-entrypoint"}, "command": []string{"image-command"}, "os": "linux", "architecture": "amd64", "healthcheck": true})
	}
	resolved, err := runtime.ResolveReplicaMetadata(context.Background(), ids, model)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Services["worker"].Entrypoint[0] != "image-entrypoint" || resolved.Services["worker"].Command[0] != "image-command" {
		t.Fatal("real image startup defaults not discovered")
	}
	if len(resolved.Services["coordinator"].Entrypoint) != 0 || resolved.Services["coordinator"].Command[0] != "explicit-command" {
		t.Fatal("explicit application override replaced")
	}
	if len(resolved.Services["toolbox"].Command) != 0 {
		t.Fatal("explicit entrypoint inherited an image command that Compose discards")
	}
	if model.Services["worker"].ImageID != "" {
		t.Fatal("source model mutated")
	}
}

func TestImageMetadataIncludesDeclaredDependenciesAndNamespaceOwnersOnly(t *testing.T) {
	ids, model, _ := httpFixture(t)
	for name, value := range model.Services {
		value.Image = "app-image"
		model.Services[name] = value
	}
	gateway := model.Services["gateway"]
	optional := false
	gateway.DependsOn = map[string]planmodel.ComposeDependency{"guard": {Condition: "service_completed_successfully"}, "absent-optional-profile": {Required: &optional}}
	gateway.NetworkMode = "service:network-owner"
	model.Services["gateway"] = gateway
	model.Services["guard"] = planmodel.ComposeService{Image: "guard-image", DependsOn: map[string]planmodel.ComposeDependency{"database": {Condition: "service_healthy"}}}
	model.Services["database"] = planmodel.ComposeService{Image: "database-image"}
	model.Services["network-owner"] = planmodel.ComposeService{Image: "network-image"}
	model.Services["unrelated"] = planmodel.ComposeService{Image: "must-not-inspect"}
	runtime := dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Project: "sample", GatewayService: "gateway", ProjectDirectory: t.TempDir()}}
	runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
		names := command.Args[4:]
		if strings.Join(names, ",") != "app-image,database-image,guard-image,network-image" {
			t.Fatalf("unexpected selected metadata: %v", command.Args)
		}
		var raw []byte
		for index := range names {
			value, _ := json.Marshal(map[string]any{"id": "sha256:" + strings.Repeat(string(rune('a'+index)), 64), "entrypoint": []string{"/app/start"}, "command": []string{}, "os": "linux", "architecture": "arm64", "healthcheck": true})
			raw = append(raw, value...)
			raw = append(raw, '\n')
		}
		return raw, nil
	}
	resolved, err := runtime.ResolveReplicaMetadata(context.Background(), ids, model)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"guard", "database", "network-owner"} {
		if resolved.Services[name].ImageID == "" {
			t.Fatalf("dependency not bound: %s", name)
		}
	}
	if resolved.Services["unrelated"].ImageID != "" {
		t.Fatal("unrelated service adopted")
	}
}

// Docker image inspect executes projections with missingkey=error; OCI image
// configurations legitimately omit Cmd, Entrypoint, or both.
func TestImageStartupProjectionAcceptsOmittedOptionalOCIFields(t *testing.T) {
	for _, config := range []map[string]any{
		{"Entrypoint": []string{"/fixture"}},
		{"Cmd": []string{"/bin/sh", "-c", "true"}},
		{},
	} {
		projection, err := template.New("image").Option("missingkey=error").Funcs(template.FuncMap{"json": func(value any) (string, error) { raw, err := json.Marshal(value); return string(raw), err }}).Parse(observation.ImageStartupProjection)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		err = projection.Execute(&output, map[string]any{"Id": "sha256:" + strings.Repeat("a", 64), "Config": config, "Os": "linux", "Architecture": "arm64"})
		if err != nil {
			t.Fatalf("valid omitted image startup field rejected: %v", err)
		}
		var decoded map[string]any
		if err = json.Unmarshal(output.Bytes(), &decoded); err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"Entrypoint", "Cmd"} {
			key := "entrypoint"
			if field == "Cmd" {
				key = "command"
			}
			if _, exists := config[field]; !exists && decoded[key] != nil {
				t.Fatal("omitted startup field was invented")
			}
		}
	}
}

func TestMissingApplicationHealthcheckFailsBeforeApply(t *testing.T) {
	ids, model, _ := httpFixture(t)
	for name, value := range model.Services {
		value.Image = "app-image"
		model.Services[name] = value
	}
	runtime := dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Project: "sample", GatewayService: "gateway"}}
	runtime.Executor = func(context.Context, docker.Command) ([]byte, error) {
		return json.Marshal(map[string]any{"id": "sha256:" + strings.Repeat("a", 64), "entrypoint": []string{"/app/start"}, "command": []string{}, "os": "linux", "architecture": "arm64", "healthcheck": false})
	}
	if _, err := runtime.ResolveReplicaMetadata(context.Background(), ids, model); err == nil || !strings.Contains(err.Error(), "healthcheck") {
		t.Fatalf("missing application readiness was not diagnosed: %v", err)
	}
}

func TestApplicationHealthcheckHonorsImageInheritanceAndComposeDisable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		image bool
		probe *planmodel.ComposeHealthcheck
		valid bool
	}{
		{"image", true, nil, true},
		{"compose", false, &planmodel.ComposeHealthcheck{Test: []string{"CMD", "/app/ready"}}, true},
		{"disabled inherited", true, &planmodel.ComposeHealthcheck{Disable: true}, false},
		{"explicit none", true, &planmodel.ComposeHealthcheck{Test: []string{"NONE"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids, model, _ := httpFixture(t)
			for name, value := range model.Services {
				value.Image = "app-image"
				value.Healthcheck = tc.probe
				model.Services[name] = value
			}
			runtime := dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Project: "sample", GatewayService: "gateway"}}
			runtime.Executor = func(context.Context, docker.Command) ([]byte, error) {
				return json.Marshal(map[string]any{"id": "sha256:" + strings.Repeat("a", 64), "entrypoint": []string{"/app/start"}, "command": []string{}, "os": "linux", "architecture": "arm64", "healthcheck": tc.image})
			}
			_, err := runtime.ResolveReplicaMetadata(context.Background(), ids, model)
			if (err == nil) != tc.valid {
				t.Fatalf("effective readiness valid=%v err=%v", tc.valid, err)
			}
		})
	}
}

func ownerRuntime(t *testing.T, contents string) (*dockerruntime.DockerRuntime, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "installation.env")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	// Decode the internal path rather than storing the owner's values in a plan.
	raw, _ := json.Marshal(map[string]any{"owner_environment_file": path, "project": "sample", "project_directory": filepath.Dir(path), "gateway_service": "gateway", "adapter": "envoy", "files": []string{filepath.Join(filepath.Dir(path), "compose.yaml")}, "env_files": []string{path}})
	var setup configuration.DockerSetup
	if err := json.Unmarshal(raw, &setup); err != nil {
		t.Fatal(err)
	}
	return &dockerruntime.DockerRuntime{Setup: setup}, path
}

func commandValues(values []string) map[string]string {
	result := map[string]string{}
	for _, value := range values {
		key, value, _ := strings.Cut(value, "=")
		result[key] = value
	}
	return result
}

func TestOwnerEnvironmentUpdatesReachEveryCommandAndModelFingerprint(t *testing.T) {
	t.Setenv("SIDECAR_IMAGE", "stale-shell:old")
	t.Setenv("CF_REGISTRY", "stale.registry/old")
	t.Setenv("ENFORCEMENT_SIDECAR_TAG", "stale")
	t.Setenv("CF_ENFORCEMENT_ADDRESS", "stale-cf:443")
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=pull\nCF_REGISTRY=first.registry/team/\nENFORCEMENT_SIDECAR_TAG=one\nCF_ENFORCEMENT_ADDRESS=first-cf:443\n")
	runtime.Setup.Environment = map[string]string{"SIDECAR_IMAGE": "stale-descriptor:old"}
	var last map[string]string
	runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
		last = commandValues(command.Environment)
		return json.Marshal(planmodel.ComposeModel{Name: "sample", Services: map[string]planmodel.ComposeService{"gateway": {Image: last["SIDECAR_IMAGE"]}}})
	}
	_, first, err := runtime.Model(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if last["SIDECAR_IMAGE"] != "first.registry/team/ioc-sidecar:one" || last["CF_ENFORCEMENT_ADDRESS"] != "first-cf:443" {
		t.Fatal("owner environment did not replace inherited selectors/runtime values")
	}
	if err := os.WriteFile(path, []byte("RUNTIME_IMAGES=pull\nCF_REGISTRY=second.registry/team\nENFORCEMENT_SIDECAR_TAG=two\nSIDECAR_IMAGE=explicit.registry/sidecar@sha256:opaque\nCF_ENFORCEMENT_ADDRESS=next-cf:443\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, second, err := runtime.Model(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first == second || last["SIDECAR_IMAGE"] != "explicit.registry/sidecar@sha256:opaque" || last["CF_ENFORCEMENT_ADDRESS"] != "next-cf:443" {
		t.Fatal("changed full reference/runtime values did not change current model")
	}
	if err := os.WriteFile(path, []byte("RUNTIME_IMAGES=pull\nCF_REGISTRY=second.registry/team\nENFORCEMENT_SIDECAR_TAG=three\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, third, err := runtime.Model(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if third == second || last["SIDECAR_IMAGE"] != "second.registry/team/ioc-sidecar:three" {
		t.Fatal("removed explicit image retained an old derived/exported reference")
	}
}

func TestOwnerEnvironmentIsLiteralAndNeverExportsBuildToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "shell-build-token")
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=local\nCF_ENFORCEMENT_TLS_CA_FILE='/trust/next ca.crt'\nGITHUB_TOKEN=owner-private-build-token\n")
	sentinel := filepath.Join(filepath.Dir(path), "must-not-exist")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("PRIVATE_LITERAL='$(touch " + sentinel + ")'\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	runtime.Setup.Environment = map[string]string{"GITHUB_TOKEN": "internal-build-token"}
	raw, err := runtimeinput.Environment(runtime.Setup, true)
	if err != nil {
		t.Fatal(err)
	}
	values := commandValues(raw)
	if _, exists := values["GITHUB_TOKEN"]; exists {
		t.Fatal("build credential escaped into runtime Docker environment")
	}
	if values["CF_ENFORCEMENT_TLS_CA_FILE"] != "/trust/next ca.crt" || values["PRIVATE_LITERAL"] != "$(touch "+sentinel+")" {
		t.Fatal("owner values were expanded instead of read literally")
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("owner file executed as shell")
	}
}

func TestOwnerEnvironmentUnavailableOrInvalidFailsClosedWithoutValues(t *testing.T) {
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=local\n")
	calls := 0
	runtime.Executor = func(context.Context, docker.Command) ([]byte, error) { calls++; return nil, nil }
	for _, invalid := range []string{"RUNTIME_IMAGES=private-secret-invalid-mode\n", "RUNTIME_IMAGES=\"private-secret-unterminated\n"} {
		os.WriteFile(path, []byte(invalid), 0600)
		if _, err := runtime.Execute(context.Background(), "read test model", docker.ReadTimeout, "info"); err == nil || strings.Contains(err.Error(), "private-secret") {
			t.Fatal("invalid owner input was accepted or exposed")
		}
	}
	os.Remove(path)
	if _, err := runtime.Execute(context.Background(), "read test model", docker.ReadTimeout, "info"); err == nil {
		t.Fatal("missing owner file retained stale runtime environment")
	}
	if calls != 0 {
		t.Fatal("Docker called after owner input failed")
	}
}

func TestOwnerImagePolicyMatchesLauncherForEveryComponent(t *testing.T) {
	helper, err := filepath.Abs("../../../../../scripts/lib/enforcement-images.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, contents := range []string{
		"RUNTIME_IMAGES=local\n",
		"RUNTIME_IMAGES=pull\n",
		"RUNTIME_IMAGES=pull\nENFORCEMENT_REGISTRY=proxy.registry/team/\nCF_REGISTRY=cf.registry/team\n",
		"RUNTIME_IMAGES=pull\nENFORCEMENT_REGISTRY=\nCF_REGISTRY=legacy.registry/team/\n",
		"RUNTIME_IMAGES=pull\nENFORCEMENT_REGISTRY=\nCF_REGISTRY=\n",
		"RUNTIME_IMAGES=pull\nENFORCEMENT_REGISTRY=proxy.registry/team\nENFORCEMENT_OPENSHELL_TAG=release\nSIDECAR_IMAGE=private.registry/sidecar@sha256:opaque\n",
		"RUNTIME_IMAGES=local\nENFORCEMENT_REGISTRY=ignored.registry/team\nCF_REGISTRY=ignored.registry/cf\n",
		"RUNTIME_IMAGES=local\nENFORCEMENT_OPENSHELL_TAG=owner-one\nSIDECAR_IMAGE=private.registry/sidecar@sha256:opaque\n",
		"RUNTIME_IMAGES=pull\nCF_REGISTRY=private.registry/team/\nENFORCEMENT_SIDECAR_TAG=owner-two\nENFORCEMENT_OPERATOR_TAG=owner-three\nDEMO_SIDECAR_IMAGE=ignored-demo-compatibility:old\n",
	} {
		runtime, path := ownerRuntime(t, contents)
		environment, err := runtimeinput.Environment(runtime.Setup, true)
		if err != nil {
			t.Fatal(err)
		}
		expected := commandValues(environment)
		script := `source "$1"
ENFORCEMENT_ENV_FILES=("$2")
ENFORCEMENT_LOCAL_ENV_FILES=("$2")
ENFORCEMENT_DISABLE_LEGACY_IMAGES=true
mode="$(enforcement_dotenv RUNTIME_IMAGES "$2")"
enforcement_resolve_images "${mode:-local}" || exit
OPERATOR_DOCKER_IMAGE="$(enforcement_image OPERATOR_DOCKER_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator-docker ioc-operator-docker)" || exit
for key in SIDECAR_IMAGE TRACEPARENT_WASM_IMAGE OPERATOR_IMAGE OPERATOR_DOCKER_IMAGE MCP_GUARD_IMAGE OPENSHELL_MIDDLEWARE_IMAGE; do printf '%s=%s\n' "$key" "${!key}"; done`
		command := exec.Command("bash", "-c", script, "image-policy-parity", helper, path)
		command.Env = []string{"PATH=" + os.Getenv("PATH")}
		output, err := command.Output()
		if err != nil {
			t.Fatalf("launcher image policy failed: %v", err)
		}
		observed := commandValues(strings.Split(strings.TrimSpace(string(output)), "\n"))
		if len(observed) != len(runtimeinput.ImagePolicies()) {
			t.Fatal("launcher component policy coverage differs")
		}
		for _, policy := range runtimeinput.ImagePolicies() {
			if observed[policy.Reference] != expected[policy.Reference] {
				t.Fatalf("launcher/backend policy differ for %s", policy.Reference)
			}
		}
	}
}

func TestOwnerRegistryRemovalClearsInheritedAndPreviouslyResolvedValues(t *testing.T) {
	t.Setenv("ENFORCEMENT_REGISTRY", "inherited.registry/proxy")
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=pull\nENFORCEMENT_REGISTRY=owner.registry/proxy/\nCF_REGISTRY=cf.registry/team\n")
	runtime.Setup.Environment = map[string]string{"ENFORCEMENT_REGISTRY": "descriptor.registry/proxy"}
	for _, step := range []struct {
		contents string
		registry string
		image    string
	}{
		{"RUNTIME_IMAGES=pull\nENFORCEMENT_REGISTRY=owner.registry/proxy/\nCF_REGISTRY=cf.registry/team\n", "owner.registry/proxy/", "owner.registry/proxy/ioc-sidecar:latest"},
		{"RUNTIME_IMAGES=pull\nCF_REGISTRY=cf.registry/team\n", "", "cf.registry/team/ioc-sidecar:latest"},
		{"RUNTIME_IMAGES=pull\n", "", "ghcr.io/ioc-project/ioc-sidecar:latest"},
	} {
		if err := os.WriteFile(path, []byte(step.contents), 0600); err != nil {
			t.Fatal(err)
		}
		raw, err := runtimeinput.Environment(runtime.Setup, true)
		if err != nil {
			t.Fatal(err)
		}
		values := commandValues(raw)
		if values["ENFORCEMENT_REGISTRY"] != step.registry || values["SIDECAR_IMAGE"] != step.image {
			t.Fatalf("registry removal retained stale policy: registry=%q image=%q", values["ENFORCEMENT_REGISTRY"], values["SIDECAR_IMAGE"])
		}
		// Reuse the resolved context to exercise the next authoritative resync.
		runtime.Setup.Environment = values
	}
}

func TestDirectRuntimeAlsoExcludesBuildToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "inherited-build-token")
	runtime := dockerruntime.DockerRuntime{Setup: configuration.DockerSetup{Environment: map[string]string{"GITHUB_TOKEN": "internal-build-token", "SIDECAR_IMAGE": "direct:unchanged"}}}
	raw, err := runtimeinput.Environment(runtime.Setup, true)
	if err != nil {
		t.Fatal(err)
	}
	values := commandValues(raw)
	if _, present := values["GITHUB_TOKEN"]; present {
		t.Fatal("direct runtime leaked build-only credential")
	}
	if values["SIDECAR_IMAGE"] != "direct:unchanged" {
		t.Fatal("direct internal image context unexpectedly changed")
	}
}

func TestOwnerEnvironmentCannotChangeTrustedDockerTransport(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix:///trusted-engine.sock")
	t.Setenv("DOCKER_CONTEXT", "trusted-context")
	pathBefore, homeBefore := os.Getenv("PATH"), os.Getenv("HOME")
	runtime, _ := ownerRuntime(t, "RUNTIME_IMAGES=local\nDOCKER_HOST=tcp://untrusted.invalid:2375\nDOCKER_CONTEXT=other\nDOCKER_CONFIG=/untrusted/config\nPATH=/untrusted/bin\nHOME=/untrusted/home\nCF_ENFORCEMENT_ADDRESS=owner-cf:443\n")
	raw, err := runtimeinput.Environment(runtime.Setup, true)
	if err != nil {
		t.Fatal(err)
	}
	values := commandValues(raw)
	if values["DOCKER_HOST"] != "unix:///trusted-engine.sock" || values["DOCKER_CONTEXT"] != "trusted-context" || values["PATH"] != pathBefore || values["HOME"] != homeBefore || values["DOCKER_CONFIG"] == "/untrusted/config" {
		t.Fatal("owner leaf changed trusted platform transport or executable lookup")
	}
	if values["CF_ENFORCEMENT_ADDRESS"] != "owner-cf:443" {
		t.Fatal("platform transport isolation suppressed legitimate CF update")
	}
}

func TestNativeRetirementDoesNotNeedOwnerEnvironmentAndStopsOnlyScopedMembers(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix:///trusted-engine.sock")
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=invalid-secret\nDOCKER_HOST=tcp://untrusted.invalid:2375\n")
	os.RemoveAll(runtime.Setup.ProjectDirectory)
	_ = path
	owned, unrelated := strings.Repeat("a", 64), strings.Repeat("b", 64)
	calls := 0
	runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
		calls++
		if info, err := os.Stat(command.Directory); err != nil || !info.IsDir() {
			t.Fatal("native retirement still depends on removed application cwd")
		}
		if commandValues(command.Environment)["DOCKER_HOST"] != "unix:///trusted-engine.sock" {
			t.Fatal("retirement switched Docker engine")
		}
		if len(command.Args) > 1 && command.Args[1] == "ls" {
			return []byte(`{"id":"` + owned + `","service":"caller","working_dir":"` + runtime.Setup.ProjectDirectory + `","oneoff":"false"}` + "\n" + `{"id":"` + unrelated + `","service":"unrelated","working_dir":"` + runtime.Setup.ProjectDirectory + `","oneoff":"false"}`), nil
		}
		if command.Args[len(command.Args)-1] != owned || strings.Contains(strings.Join(command.Args, " "), unrelated) {
			t.Fatal("retirement affected unselected member")
		}
		return nil, nil
	}
	if err := runtime.Stop(context.Background(), []string{"caller"}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal("retirement did not list and stop explicit scoped members")
	}
	if _, err := runtime.Execute(context.Background(), "normal model observation", docker.ReadTimeout, "info"); err == nil || calls != 2 {
		t.Fatal("normal qualification fell back after owner source disappeared")
	}
}

func TestOwnerImagePolicyHasNoMediationService(t *testing.T) {
	runtime, _ := ownerRuntime(t, "RUNTIME_IMAGES=local\n")
	environment, err := runtimeinput.Environment(runtime.Setup, true)
	if err != nil {
		t.Fatal(err)
	}
	for key := range commandValues(environment) {
		if key == "MEDIATION_CORE_IMAGE" || key == "ENFORCEMENT_PROXY_MEDIATION_TAG" {
			t.Fatalf("retired mediation service image selector generated: %s", key)
		}
	}
}

func TestDockerEventsAreScopedAndCannotAssertAnIdentity(t *testing.T) {
	for _, test := range []struct {
		raw    string
		wanted bool
	}{
		{`{"project":"selected","type":"container","action":"die"}`, true},
		{`{"project":"selected","type":"network","action":"disconnect"}`, true},
		{`{"project":"other","type":"container","action":"die"}`, false},
		{`{"project":"selected","type":"container","action":"exec_start"}`, false},
		{`{"project":"selected","type":"container","action":""}`, false},
		{`{"project":"selected","type":"container","action":"die","agent_id":"claim"}`, false},
		{`{"project":"selected","project":"other","type":"container","action":"die"}`, false},
	} {
		if got := observation.ScopedEvent([]byte(test.raw), "selected"); got != test.wanted {
			t.Fatalf("event selection: got %v wanted %v", got, test.wanted)
		}
	}
}
func TestDockerEventsCoalesceWithoutDelayingCancellation(t *testing.T) {
	changed := make(chan struct{}, 1)
	observation.NotifyChange(changed)
	observation.NotifyChange(changed)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	if dockerruntime.WaitDockerReconcile(ctx, changed) {
		t.Fatal("cancelled controller continued")
	}
	if time.Since(started) > time.Second {
		t.Fatal("event burst delayed cancellation")
	}
}

func TestDockerRuntimeRejectsComposeWithoutNativePathReferenceCapability(t *testing.T) {
	runtime, _, _ := runtimeFixture(t)
	runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
		if slices.Contains(command.Args, "--no-env-resolution") {
			return nil, errors.New("unknown flag")
		}
		return []byte(`{"name":"sample","services":{"worker":{"image":"native:pinned"}}}`), nil
	}
	if _, _, err := runtime.Model(context.Background()); err == nil || !strings.Contains(err.Error(), "Compose 5.1.4+") || !strings.Contains(err.Error(), "--no-env-resolution") {
		t.Fatalf("missing native reference capability did not provide actionable failure: %v", err)
	}
}

func TestDockerRuntimeRejectsInformationalResponseForwarding(t *testing.T) {
	for _, key := range []string{"proxy_100_continue", "proxy100Continue"} {
		for _, value := range []any{true, "false", nil, false} {
			t.Run(fmt.Sprintf("%s/%v", key, value), func(t *testing.T) {
				runtime, plan, _ := runtimeFixture(t)
				var bootstrap map[string]any
				if err := json.Unmarshal(plan.EnvoyConfig, &bootstrap); err != nil {
					t.Fatal(err)
				}
				listener := bootstrap["static_resources"].(map[string]any)["listeners"].([]any)[0].(map[string]any)
				hcm := listener["filter_chains"].([]any)[0].(map[string]any)["filters"].([]any)[0].(map[string]any)["typed_config"].(map[string]any)
				hcm[key] = value
				plan.EnvoyConfig, _ = json.Marshal(bootstrap)
				_, err := runtime.Verify(context.Background(), plan)
				if (err == nil) != (value == false) {
					t.Fatalf("qualification error=%v, proxy flag=%v", err, value)
				}
			})
		}
	}
}
