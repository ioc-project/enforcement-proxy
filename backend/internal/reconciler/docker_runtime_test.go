// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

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
)

func runtimeFixture(t *testing.T) (DockerRuntime, HTTPPlan, []map[string]any) {
	t.Helper()
	plan, opts := materializeFixture(t)
	setup := DockerSetup{Bootstrap: "posix", Version: 1, Adapter: "envoy", Installation: opts.Installation, Project: "sample", ProjectDirectory: opts.OutputDirectory, Files: []string{filepath.Join(opts.OutputDirectory, "compose.yaml")}, OutputDirectory: opts.OutputDirectory, GatewayService: "gateway", GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort}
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
	runtime := DockerRuntime{Setup: setup}
	runtime.run = runtimeInspector(inspections)
	return runtime, plan, inspections
}

func runtimeInspector(items []map[string]any) dockerRuntimeExecutor {
	return func(ctx context.Context, command dockerRuntimeCommand) ([]byte, error) {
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
	runtime.run = runtimeInspector(items)
	if _, err := runtime.Verify(context.Background(), plan); err == nil {
		t.Fatal("Linux accepted a different host mount")
	}
	delegate := runtime.run
	runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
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
	runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
		if cmd.Directory != runtime.Setup.ProjectDirectory || !slices.Contains(cmd.Args, "--format") || !slices.Contains(cmd.Args, "json") {
			t.Fatal("unscoped model command")
		}
		return raw, nil
	}
	model, fingerprint, err := runtime.Model(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if fingerprint != fmt.Sprintf("%x", sum) {
		t.Fatal("drift fingerprint does not cover whole normalized config")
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
}

func TestDockerRuntimeApplyStopsBeforeScopedRecreation(t *testing.T) {
	runtime, plan, _ := runtimeFixture(t)
	runtime.Setup.Environment = map[string]string{"RUNTIME_PROFILE": "envoy"}
	runtime.Setup.EnvFiles = []string{"runtime.env"}
	var commands []dockerRuntimeCommand
	runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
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
	runtime.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) {
		calls++
		return []byte("secret-output"), errors.New("API_KEY=secret-value")
	}
	override := filepath.Join(runtime.Setup.OutputDirectory, "generations", plan.Generation, "compose.override.json")
	err := runtime.Apply(context.Background(), plan, override, nil)
	if err == nil || calls != 1 || strings.Contains(err.Error(), "secret") {
		t.Fatal("failed stop applied changes or leaked command diagnostics")
	}
	runtime.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) { return []byte("secret-invalid-json"), nil }
	if _, _, err := runtime.Model(context.Background()); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("model leaked raw configuration")
	}
	calls = 0
	runtime.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) {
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
			runtime.run = runtimeInspector(items)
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
	runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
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
	runtime.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) { calls++; return nil, nil }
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
	runtime.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) {
		return make([]byte, maxDockerOutput+1), nil
	}
	if _, _, err := runtime.Model(context.Background()); err == nil {
		t.Fatal("unbounded output accepted")
	}
}

func TestDockerRuntimeInspectTemplateFiltersActualOutput(t *testing.T) {
	format, err := template.New("inspect").Option("missingkey=error").Funcs(template.FuncMap{"json": func(value any) string { raw, _ := json.Marshal(value); return string(raw) }, "split": strings.Split}).Parse(runtimeInspectFormat("gateway"))
	if err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"Image": "sha256:" + strings.Repeat("b", 64), "Id": strings.Repeat("a", 64), "Config": map[string]any{"Labels": map[string]string{"com.docker.compose.project": "sample", "com.docker.compose.service": "worker"}, "Env": []string{"API_KEY=super-secret-value", "MAS_ID=canonical-mas", "AGENT_ID=canonical-agent"}}, "State": map[string]any{"Status": "running", "Running": true, "Health": map[string]string{"Status": "healthy"}, "Error": "secret-error", "StartedAt": "2026-10-30T12:00:00Z"}, "RestartCount": 0, "HostConfig": map[string]any{"NetworkMode": "default", "PidMode": "", "Tmpfs": map[string]string{}}, "NetworkSettings": map[string]any{"Networks": map[string]any{}}, "Mounts": []any{}, "Path": "application", "Args": []string{"--token", "secret-argument"}}
	var output bytes.Buffer
	if err := format.Execute(&output, input); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "secret") || strings.Contains(output.String(), "API_KEY") {
		t.Fatal("inspect emitted unrelated sensitive fields")
	}
	var item runtimeInspection
	if err := json.Unmarshal(output.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(item.Environment, []string{"MAS_ID=canonical-mas", "AGENT_ID=canonical-agent"}) || len(item.Args) != 0 || item.Path != "" {
		t.Fatal("inspect discarded needed identity or emitted application command")
	}
	delete(input["State"].(map[string]any), "Health")
	output.Reset()
	if err := format.Execute(&output, input); err != nil {
		t.Fatalf("container without healthcheck broke runtime projection: %v", err)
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
			item["networks"] = []DockerNetwork{}
		}
	}
	owner := map[string]any{"id": ownerID, "project": "sample", "service": "anchor", "working_dir": runtime.Setup.ProjectDirectory, "oneoff": "False", "state": "running", "running": true, "errored": false, "started_at": "2026-10-30T12:00:00Z", "restart_count": 0, "network_mode": "sample_default", "networks": []map[string]any{{"name": "sample_default", "network_id": "network-1", "endpoint_id": "anchor", "ip_address": "172.30.0.99"}}}
	delegate := runtimeInspector(items)
	ownerReads := 0
	runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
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
	raw := []byte("services:\n  application:\n    image: application:selected\n  envoy:\n    image: envoy:selected\n    profiles: [envoy]\n  agentbridge:\n    image: shadi:selected\n    profiles: [shadi]\n  controller:\n    image: controller:selected\n    profiles: [controller]\n")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, adapter := range []string{"envoy", "shadi"} {
		runtime := DockerRuntime{Setup: DockerSetup{Adapter: adapter, Project: "profile-check", ProjectDirectory: directory, Files: []string{file}, Environment: map[string]string{"COMPOSE_PROFILES": ""}}}
		model, _, err := runtime.Model(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		target, other := "envoy", "agentbridge"
		if adapter == "shadi" {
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
