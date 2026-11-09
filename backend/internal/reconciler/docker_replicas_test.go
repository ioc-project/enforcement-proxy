// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func replicaModelFixture(t *testing.T) (IdentityConfig, ComposeModel, ReplicaOptions) {
	t.Helper()
	two := 2
	three := 3
	ids := IdentityConfig{Workspace: "default", MASID: "declared-mas", Workloads: []WorkloadIdentity{{Reference: "compose:project/service:caller", Kind: AgentResource, AgentID: "declared-agent"}, {Reference: "compose:project/service:tools", Kind: MCPResource, MCPServerID: "declared-tools"}}}
	service := func() ComposeService {
		return ComposeService{Image: "image:selected", ImageID: "sha256:" + strings.Repeat("a", 64), Entrypoint: []string{"/app/server"}, Environment: map[string]string{}}
	}
	caller := service()
	caller.Scale = &two
	caller.Environment["MCP_SERVER_URL"] = "http://tools:8001/mcp"
	tool := service()
	tool.Deploy.Replicas = &three
	model := ComposeModel{Name: "project", Services: map[string]ComposeService{"caller": caller, "tools": tool, "gateway": service()}}
	return ids, model, ReplicaOptions{Bootstrap: "posix", Installation: "installation", Epoch: "epoch", OutputDirectory: t.TempDir(), GatewayService: "gateway"}
}
func buildReplicaFixture(t *testing.T) (HTTPPlan, DockerSetup) {
	t.Helper()
	ids, model, options := replicaModelFixture(t)
	exp, err := ExpandDockerReplicas(ids, model, options)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := BuildHTTPPlan(ids, exp.Model, EnvoyOptions{ReplicaSources: exp.ReplicaSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444})
	if err != nil {
		t.Fatal(err)
	}
	plan.Replicas = exp
	plan.ComposeOverride, err = MergeReplicaOverride(plan, exp, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	return plan, DockerSetup{Version: 1, Adapter: "envoy", Bootstrap: "posix", Installation: options.Installation, Project: "project", ProjectDirectory: options.OutputDirectory, Files: []string{filepath.Join(options.OutputDirectory, "compose.yaml")}, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444}
}

func TestDockerReplicaExpansionKeepsCanonicalIdentitiesAndUniquePhysicalSources(t *testing.T) {
	plan, _ := buildReplicaFixture(t)
	if len(plan.Workloads) != 5 || len(plan.SourceSANs) != 2 || len(plan.Routes) != 4 || len(plan.Replicas.Startup) != 6 {
		t.Fatalf("desired counts workload=%d SAN=%d routes=%d startup=%d", len(plan.Workloads), len(plan.SourceSANs), len(plan.Routes), len(plan.Replicas.Startup))
	}
	sans := map[string]bool{}
	for _, san := range plan.SourceSANs {
		if sans[san] {
			t.Fatal("replicas reused a source SAN")
		}
		sans[san] = true
	}
	for _, route := range plan.Routes {
		if route.MASID != "declared-mas" || route.SourceAgentID != "declared-agent" || route.DestinationAgentID != "declared-tools" || route.Upstream.Host != "tools" {
			t.Fatal("replica expansion changed canonical identity or logical destination")
		}
	}
	for _, slot := range plan.Replicas.Slots["tools"] {
		service := plan.Replicas.Model.Services[slot.Service]
		if !slices.Contains(service.Networks["default"].Aliases, "tools") {
			t.Fatal("destination replicas lost their original local DNS alias")
		}
	}
	if !strings.Contains(string(plan.ComposeOverride), "!override") {
		t.Fatal("Compose replace semantics were lost")
	}
}

func TestDockerReplicaExpansionRejectsMissingRealImageMetadataAndImplicitBootstrap(t *testing.T) {
	ids, model, options := replicaModelFixture(t)
	missing := model.Services["caller"]
	missing.ImageID = ""
	model.Services["caller"] = missing
	if _, err := ExpandDockerReplicas(ids, model, options); err == nil {
		t.Fatal("missing actual image identity was accepted")
	}
	_, model, options = replicaModelFixture(t)
	options.Bootstrap = ""
	if _, err := ExpandDockerReplicas(ids, model, options); err == nil {
		t.Fatal("implicit shell integration was accepted")
	}
}

func TestDockerStartupFenceShellQuotesAndBindsKernelProcessIdentity(t *testing.T) {
	script, err := dockerStartupScript(DockerStartupFence{Service: "caller", Epoch: "epoch", Generation: "generation", Argv: []string{"/app/real-agent", "argument ' with spaces", "line\nbreak"}})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("/bin/sh", "-n")
	command.Stdin = strings.NewReader(string(script))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("invalid fixed startup script: %v %s", err, output)
	}
	if strings.Contains(string(script), "$HOSTNAME") || !strings.Contains(string(script), "/etc/hostname") || !strings.Contains(string(script), "/proc/1/stat") || !strings.Contains(string(script), "token_ticks") {
		t.Fatal("startup depends on untrusted app metadata")
	}
	id := strings.Repeat("a", 64)
	raw := replicaProcessOutput(id, "42")
	receipt, err := parseReplicaProcessIdentity(raw, id)
	if err != nil || receipt.Ticks != "42" {
		t.Fatal("kernel PID 1 start time was not selected")
	}
	if _, err := parseReplicaProcessIdentity([]byte("application-asserted\n1 (sh) S\n"), id); err == nil {
		t.Fatal("unbound hostname was accepted")
	}
}
func replicaProcessOutput(id, ticks string) []byte {
	fields := make([]string, 20)
	for i := range fields {
		fields[i] = "0"
	}
	fields[0] = "S"
	fields[19] = ticks
	number, _ := strconv.ParseUint(id[len(id)-8:], 16, 64)
	return []byte(id[:12] + "\n1 (sh) " + strings.Join(fields, " ") + fmt.Sprintf("\npid:[%d]\n00000000-0000-4000-8000-%012d\n", number+1, number+1))
}

func replicaRuntimeFixture(t *testing.T) (*DockerRuntime, HTTPPlan, map[string]string) {
	t.Helper()
	plan, setup := buildReplicaFixture(t)
	return replicaRuntimePlanFixture(t, plan, setup)
}

func replicaRuntimePlanFixture(t *testing.T, plan HTTPPlan, setup DockerSetup) (*DockerRuntime, HTTPPlan, map[string]string) {
	t.Helper()
	ticks := map[string]string{}
	items := []runtimeInspection{}
	index := 0
	for _, service := range materialSortedNames(plan.Replicas.Startup) {
		index++
		id := fmt.Sprintf("%064x", index)
		ticks[id] = "12345"
		yes, no := true, false
		privatePIDMode := ""
		processTmpfs := replicaProcessTmpfsOptions
		item := runtimeInspection{ID: id, ImageID: plan.Replicas.Model.Services[service].ImageID, Project: setup.Project, Service: service, WorkingDir: setup.ProjectDirectory, ConfigFiles: strings.Join(append(slices.Clone(setup.Files), filepath.Join(setup.OutputDirectory, "generations", plan.Generation, "compose.override.json")), ","), Oneoff: "false", State: "running", Running: &yes, Health: "healthy", Errored: &no, StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), NetworkMode: "project_default", PIDMode: &privatePIDMode, StartupTmpfs: &processTmpfs, TmpfsTargets: []string{replicaProcessDirectory}, Networks: []DockerNetwork{{Name: "project_default", IPAddress: "10.0.0.2"}}, Path: "/bin/sh", Args: []string{"/ioc-startup/start.sh"}}
		want := plan.Workloads[service]
		if service == setup.GatewayService && plan.SHADi != nil {
			want = plan.SHADi.Verifier
		} else if service == setup.GatewayService {
			want.Volumes = []VolumeMount{{Type: "bind", Source: filepath.Join(setup.OutputDirectory, "generations", plan.Generation, "envoy"), Target: "/etc/envoy", ReadOnly: true}, {Type: "bind", Source: filepath.Join(setup.OutputDirectory, "control"), Target: "/etc/ioc/control", ReadOnly: true}}
		}
		for key, value := range want.Environment {
			item.Environment = append(item.Environment, key+"="+value)
		}
		for _, mount := range append(want.Volumes, ReplicaFenceMounts(plan, service)...) {
			rw := !mount.ReadOnly
			item.Mounts = append(item.Mounts, runtimeMount{Type: mount.Type, Source: mount.Source, Target: mount.Target, RW: &rw})
		}
		items = append(items, item)
	}
	runtime := &DockerRuntime{Setup: setup}
	runtime.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
		switch command.Args[0] {
		case "compose":
			if !slices.Contains(command.Args, "ps") {
				return nil, fmt.Errorf("unexpected mutation")
			}
			ids := []string{}
			for _, item := range items {
				ids = append(ids, item.ID)
			}
			return []byte(strings.Join(ids, "\n")), nil
		case "info":
			return []byte("Linux"), nil
		case "container":
			var output strings.Builder
			for _, item := range items {
				raw, _ := json.Marshal(item)
				output.Write(raw)
				output.WriteByte('\n')
			}
			return []byte(output.String()), nil
		case "exec":
			if len(command.Args) != 5 || command.Args[2] != "/bin/sh" || command.Args[3] != "-c" || command.Args[4] != replicaProcessIdentityCommand {
				return nil, fmt.Errorf("unexpected execution command")
			}
			return replicaProcessOutput(command.Args[1], ticks[command.Args[1]]), nil
		default:
			return nil, fmt.Errorf("unexpected Docker operation")
		}
	}
	return runtime, plan, ticks
}

func TestDockerReplicaStartupRenewalCannotReleaseReplacementOrRestart(t *testing.T) {
	runtime, plan, ticks := replicaRuntimeFixture(t)
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	first := materialSortedNames(plan.Replicas.Startup)[0]
	path := filepath.Join(plan.Replicas.Startup[first].ControlDirectory, "ready")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for id := range ticks {
		ticks[id] = "12346"
		break
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("restarted PID 1 reused its prior readiness")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("renewal refreshed a stale physical receipt")
	}
}

func TestDockerReplicaDependenciesAreScopedOrderedAndNeverStartFencedOriginals(t *testing.T) {
	plan, setup := buildReplicaFixture(t)
	gateway := plan.Replicas.Model.Services["gateway"]
	gateway.DependsOn = map[string]ComposeDependency{"plugin": {Condition: "service_completed_successfully"}, "core": {Condition: "service_started"}}
	plan.Replicas.Model.Services["gateway"] = gateway
	plan.Replicas.Model.Services["plugin"] = ComposeService{ImageID: "sha256:" + strings.Repeat("c", 64), Entrypoint: []string{"/dependency"}}
	plan.Replicas.Model.Services["core"] = ComposeService{ImageID: "sha256:" + strings.Repeat("c", 64), Entrypoint: []string{"/dependency"}, DependsOn: map[string]ComposeDependency{"database": {Condition: "service_healthy"}}}
	plan.Replicas.Model.Services["database"] = ComposeService{ImageID: "sha256:" + strings.Repeat("c", 64), Entrypoint: []string{"/dependency"}}
	calls := []string{}
	selected := []string{}
	runtime := &DockerRuntime{Setup: setup}
	runtime.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
		if command.Args[0] == "compose" {
			if slices.Contains(command.Args, "up") {
				name := command.Args[len(command.Args)-1]
				if !slices.Contains(command.Args, "--no-deps") || !slices.Contains(command.Args, "--no-build") || name == "caller" || name == "tools" {
					return nil, fmt.Errorf("unsafe dependency startup")
				}
				calls = append(calls, name)
				return nil, nil
			}
			if index := slices.Index(command.Args, "ps"); index >= 0 {
				selected = command.Args[index+3:]
				ids := []string{}
				for _, name := range selected {
					ids = append(ids, shortHash(name)+shortHash(name))
				}
				return []byte(strings.Join(ids, "\n")), nil
			}
		}
		if command.Args[0] == "container" {
			var output strings.Builder
			for _, name := range selected {
				state, health, running := "running", "healthy", true
				if name == "plugin" {
					state, health, running = "exited", "", false
				}
				raw, _ := json.Marshal(replicaDependencyObservation{ID: shortHash(name) + shortHash(name), ImageID: "sha256:" + strings.Repeat("c", 64), Path: "/dependency", StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Project: setup.Project, Service: name, WorkingDir: setup.ProjectDirectory, Oneoff: "false", State: state, Health: health, Running: running, ExitCode: 0})
				output.Write(raw)
				output.WriteByte('\n')
			}
			return []byte(output.String()), nil
		}
		return nil, fmt.Errorf("unexpected dependency operation")
	}
	if err := runtime.EnsureReplicaDependencies(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if slices.Index(calls, "database") > slices.Index(calls, "core") || len(calls) != 3 {
		t.Fatalf("dependency readiness order changed: %v", calls)
	}
	external := plan.Replicas.Model.Services["core"]
	external.DependsOn["gateway"] = ComposeDependency{Condition: "service_started"}
	plan.Replicas.Model.Services["core"] = external
	if _, err := replicaDependencyRequirements(plan.Replicas); err == nil {
		t.Fatal("external dependency back-edge can deadlock fenced startup")
	}
}

func TestDockerReplicaOverrideIsAcceptedAsYAMLInExistingJSONArtifact(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker CLI is required for read-only Compose rendering")
	}
	ids, base, options := replicaModelFixture(t)
	caller := base.Services["caller"]
	caller.Ports = []json.RawMessage{json.RawMessage(`{"target":8000,"published":"18000","host_ip":"127.0.0.1","protocol":"tcp"}`)}
	caller.Environment["PRIVATE_APPLICATION_VALUE"] = "unit-private-value"
	base.Services["caller"] = caller
	directory := t.TempDir()
	source := filepath.Join(directory, "base.json")
	raw, _ := json.Marshal(base)
	if err := os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	render := func(paths ...string) []byte {
		args := []string{"compose", "--env-file", "/dev/null", "-p", "project", "--profile", "*"}
		for _, path := range paths {
			args = append(args, "-f", path)
		}
		args = append(args, "config", "--format", "json")
		result := exec.Command("docker", args...)
		output, err := result.CombinedOutput()
		if err != nil {
			t.Fatalf("read-only Compose rejected actual generated input: %v %s", err, output)
		}
		return output
	}
	var normalized ComposeModel
	if err := json.Unmarshal(render(source), &normalized); err != nil {
		t.Fatal(err)
	}
	// Supply only typed image-inspect metadata as the mock platform boundary.
	for name, service := range normalized.Services {
		service.ImageID = base.Services[name].ImageID
		normalized.Services[name] = service
	}
	expansion, err := ExpandDockerReplicas(ids, normalized, options)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := BuildHTTPPlan(ids, expansion.Model, EnvoyOptions{ReplicaSources: expansion.ReplicaSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444})
	if err != nil {
		t.Fatal(err)
	}
	override, err := MergeReplicaOverride(plan, expansion, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(override), "unit-private-value") {
		t.Fatal("replica artifact copied unrelated application environment")
	}
	path := filepath.Join(directory, "compose.override.json")
	if err := os.WriteFile(path, override, 0600); err != nil {
		t.Fatal(err)
	}
	var actual ComposeModel
	if err := json.Unmarshal(render(source, path), &actual); err != nil {
		t.Fatal(err)
	}
	for original, slots := range expansion.Slots {
		if actual.Services[original].Scale == nil || *actual.Services[original].Scale != 0 {
			t.Fatal("original scaled workload can still start")
		}
		for _, slot := range slots {
			service := actual.Services[slot.Service]
			if service.Scale == nil || *service.Scale != 1 || !slices.Equal(service.Entrypoint, []string{"/bin/sh", "/ioc-startup/start.sh"}) || len(service.Command) != 0 {
				t.Fatal("normalized slot does not use exactly one fenced process")
			}
			if slot.Index > 0 && len(service.Ports) > 0 {
				t.Fatal("replica inherited a conflicting fixed host port")
			}
		}
	}
}

func TestDockerSHADiReplicasGeneratePrivatePairsAndOneCanonicalTransportRoute(t *testing.T) {
	ids, model, options := replicaModelFixture(t)
	caller := model.Services["caller"]
	caller.Environment["SHADI_MCP_HOST_SERVICE"] = "caller-native"
	caller.Environment["SHADI_MCP_TOOLS"] = `["calculate"]`
	caller.Volumes = []VolumeMount{{Type: "volume", Source: "caller-ipc", Target: "/run/mcp"}}
	model.Services["caller"] = caller
	tools := model.Services["tools"]
	tools.Environment["SHADI_MCP_HOST_SERVICE"] = "tools-native"
	model.Services["tools"] = tools
	host := func(role string) ComposeService {
		return ComposeService{Image: "native:selected", ImageID: "sha256:" + strings.Repeat("b", 64), Entrypoint: []string{"/usr/local/bin/ioc-slim-mcp-host"}, Environment: map[string]string{"MCP_ROLE": role}}
	}
	client := host("client")
	client.Volumes = []VolumeMount{{Type: "volume", Source: "caller-ipc", Target: "/run/host"}}
	model.Services["caller-native"] = client
	model.Services["tools-native"] = host("server")
	gateway := model.Services["gateway"]
	gateway.Entrypoint = []string{"/ioc-shadi-verifier"}
	model.Services["gateway"] = gateway
	expansion, err := ExpandDockerReplicas(ids, model, options)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := BuildSHADiPlan(ids, expansion.Model, SHADiOptions{ReplicaSources: expansion.ReplicaSources, ReplicaHosts: expansion.HostSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, VerifierService: "gateway", VerifierHost: "gateway", ListenerPort: 8443})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Workloads) != 10 || len(plan.SHADi.Hosts) != 5 || len(plan.SHADi.Routes) != 1 || plan.SHADi.Routes[0].Protocol != "mcp" {
		t.Fatalf("replica group topology differs: apps/hosts=%d physicalhosts=%d routes=%d", len(plan.Workloads), len(plan.SHADi.Hosts), len(plan.SHADi.Routes))
	}
	private := map[string]bool{}
	for index, slot := range expansion.Slots["caller"] {
		app := expansion.Model.Services[slot.Service]
		hostSlot := expansion.Slots["caller-native"][index]
		sidecar := expansion.Model.Services[hostSlot.Service]
		if len(app.Volumes) != 1 || app.Volumes[0].Source != sidecar.Volumes[0].Source || private[app.Volumes[0].Source] {
			t.Fatal("trusted host socket volume is shared across replica instances")
		}
		private[app.Volumes[0].Source] = true
	}
	sans := map[string]bool{}
	for _, h := range plan.SHADi.Hosts {
		if h.LogicalService == "" || sans[h.Identity.CertificateURI] {
			t.Fatal("physical hosts lost their logical group or unique certificate binding")
		}
		sans[h.Identity.CertificateURI] = true
		if h.Role == "server" && !strings.Contains(h.Executor, h.Workload) {
			t.Fatal("replica receiver does not execute its own physical backend")
		}
	}
}

func TestDockerReplicaDependencyClosureIncludesNamespaceAndRejectsStaleCompletedGuard(t *testing.T) {
	plan, setup := buildReplicaFixture(t)
	image := "sha256:" + strings.Repeat("c", 64)
	gateway := plan.Replicas.Model.Services["gateway"]
	gateway.NetworkMode = "service:namespace-anchor"
	gateway.DependsOn = map[string]ComposeDependency{"guard": {Condition: "service_completed_successfully"}}
	plan.Replicas.Model.Services["gateway"] = gateway
	plan.Replicas.Model.Services["namespace-anchor"] = ComposeService{ImageID: image, Entrypoint: []string{"/anchor"}}
	plan.Replicas.Model.Services["guard"] = ComposeService{ImageID: image, Entrypoint: []string{"/guard"}, NetworkMode: "service:namespace-anchor"}
	requirements, err := replicaDependencyRequirements(plan.Replicas)
	if err != nil {
		t.Fatal(err)
	}
	if requirements["namespace-anchor"] != "service_started" || requirements["guard"] != "service_completed_successfully" {
		t.Fatal("implicit namespace or completed guard precondition was dropped")
	}
	anchorID, guardID := strings.Repeat("c", 64), strings.Repeat("d", 64)
	started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	observed := []replicaDependencyObservation{{ID: anchorID, ImageID: image, Project: setup.Project, Service: "namespace-anchor", WorkingDir: setup.ProjectDirectory, Oneoff: "false", State: "running", Running: true, StartedAt: started, Path: "/anchor"}, {ID: guardID, ImageID: image, Project: setup.Project, Service: "guard", WorkingDir: setup.ProjectDirectory, Oneoff: "false", State: "exited", ExitCode: 0, StartedAt: started.Add(time.Second), NetworkMode: "container:" + anchorID, Path: "/guard"}}
	runtime := &DockerRuntime{Setup: setup}
	runtime.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
		if command.Args[0] == "compose" && slices.Contains(command.Args, "ps") {
			return []byte(anchorID + "\n" + guardID), nil
		}
		if command.Args[0] == "container" {
			var output strings.Builder
			for _, item := range observed {
				raw, _ := json.Marshal(item)
				output.Write(raw)
				output.WriteByte('\n')
			}
			return []byte(output.String()), nil
		}
		return nil, fmt.Errorf("dependency renewal attempted a mutation")
	}
	if err := runtime.verifyReplicaDependencies(context.Background(), plan, requirements); err != nil {
		t.Fatal(err)
	}
	observed[0].StartedAt = started.Add(2 * time.Second)
	if err := runtime.verifyReplicaDependencies(context.Background(), plan, requirements); err == nil {
		t.Fatal("old completed guard was accepted for a replacement namespace process")
	}
}

func TestDockerReplicaExpansionRejectsSharedExternalNamespaceAndFixedAddresses(t *testing.T) {
	for _, mode := range []string{"namespace", "fixed-address"} {
		t.Run(mode, func(t *testing.T) {
			ids, model, options := replicaModelFixture(t)
			caller := model.Services["caller"]
			if mode == "namespace" {
				caller.NetworkMode = "service:external-anchor"
			} else {
				caller.Networks = map[string]ComposeNetwork{"default": {IPv4Address: "192.0.2.10"}}
			}
			model.Services["caller"] = caller
			if _, err := ExpandDockerReplicas(ids, model, options); err == nil {
				t.Fatal("ambiguous physical replica placement was accepted")
			}
		})
	}
}

func TestEnvoyAdapterHealthcheckIsGeneratedWithoutManualRecipe(t *testing.T) {
	plan, _ := buildReplicaFixture(t)
	if !strings.Contains(string(plan.ComposeOverride), "healthcheck:") || !strings.Contains(string(plan.ComposeOverride), "validate") {
		t.Fatal("generated Envoy lacks its native configuration readiness probe")
	}
}

func TestSHADiReceiversAndBackendsBecomeReadyBeforeSendersRelease(t *testing.T) {
	for _, failure := range []string{"none", "cancel", "namespace-change"} {
		fail := failure != "none"
		t.Run(failure, func(t *testing.T) {
			runtime, plan := shadiStagedRuntimeFixture(t)
			receiver, backend, sender := "worker-host", "worker", "planner-host"
			original := runtime.run
			observations := 0
			sawReceiverStage := false
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime.run = func(ctx context.Context, command dockerRuntimeCommand) ([]byte, error) {
				raw, err := original(ctx, command)
				if command.Args[0] == "container" {
					observations++
					receiving := true
					for _, service := range []string{receiver, backend} {
						if _, err := os.Stat(filepath.Join(plan.Replicas.Startup[service].ControlDirectory, "ready")); err != nil {
							receiving = false
						}
					}
					if receiving {
						sawReceiverStage = true
						if _, err := os.Stat(filepath.Join(plan.Replicas.Startup[sender].ControlDirectory, "ready")); !os.IsNotExist(err) {
							t.Fatal("sender released before receiver readiness")
						}
						if failure == "cancel" {
							cancel()
							raw = []byte(strings.ReplaceAll(string(raw), `"health":"healthy"`, `"health":"starting"`))
						}
					}
				}
				if command.Args[0] == "exec" && sawReceiverStage && failure == "namespace-change" {
					lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
					lines[2] = "pid:[4026533999]"
					raw = []byte(strings.Join(lines, "\n") + "\n")
				}
				return raw, err
			}
			err := runtime.StageReplicaFences(ctx, plan)
			if !sawReceiverStage {
				t.Fatalf("receiver readiness was never qualified separately: %v", err)
			}
			if fail {
				if err == nil {
					t.Fatal("changed or canceled receiver readiness stage succeeded")
				}
				if _, err := os.Stat(filepath.Join(plan.Replicas.Startup[sender].ControlDirectory, "ready")); !os.IsNotExist(err) {
					t.Fatal("failed receiver stage released sender")
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDockerReplicaRenewalJournalOnlyFailureDoesNotFenceAdmission(t *testing.T) {
	runtime, plan, _ := replicaRuntimeFixture(t)
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	gateway := plan.Replicas.Model.Services[runtime.Setup.GatewayService]
	gateway.Environment = map[string]string{"AUDIT_JOURNAL_ADDRESS": "journal:8081", "CF_ENFORCEMENT_ADDRESS": "transport:50051"}
	gateway.Environment["OWNER_SECRET"] = "never-retained"
	projectionRun := runtime.run
	runtime.run = func(_ context.Context, _ dockerRuntimeCommand) ([]byte, error) {
		return json.Marshal(ComposeModel{Name: runtime.Setup.Project, Services: map[string]ComposeService{runtime.Setup.GatewayService: gateway}})
	}
	projected, _, err := runtime.Model(context.Background())
	runtime.run = projectionRun
	if err != nil {
		t.Fatal(err)
	}
	imageID := gateway.ImageID
	gateway = projected.Services[runtime.Setup.GatewayService]
	gateway.ImageID = imageID
	if gateway.Environment["OWNER_SECRET"] != "" {
		t.Fatal("unrelated secret retained in model")
	}

	gateway.DependsOn = map[string]ComposeDependency{"journal": {Condition: "service_started"}, "transport": {Condition: "service_started"}}
	plan.Replicas.Model.Services[runtime.Setup.GatewayService] = gateway
	image := "sha256:" + strings.Repeat("c", 64)
	plan.Replicas.Model.Services["journal"] = ComposeService{DependsOn: map[string]ComposeDependency{"database": {Condition: "service_healthy"}}}
	plan.Replicas.Model.Services["database"] = ComposeService{}
	plan.Replicas.Model.Services["transport"] = ComposeService{ImageID: image, Entrypoint: []string{"/transport"}}
	initial, err := replicaDependencyRequirements(plan.Replicas)
	if err != nil || initial["database"] != "service_healthy" {
		t.Fatalf("initial journal prerequisite lost: %v %v", initial, err)
	}
	original := runtime.run
	healthy := true
	id := strings.Repeat("e", 64)
	runtime.run = func(ctx context.Context, command dockerRuntimeCommand) ([]byte, error) {
		if command.Args[0] == "compose" && slices.Contains(command.Args, "ps") && slices.Contains(command.Args, "transport") {
			if slices.Contains(command.Args, "journal") || slices.Contains(command.Args, "database") {
				return nil, fmt.Errorf("journal is unavailable")
			}
			return []byte(id), nil
		}
		if command.Args[0] == "container" && slices.Contains(command.Args, id) {
			return json.Marshal(replicaDependencyObservation{ID: id, ImageID: image, Project: runtime.Setup.Project, Service: "transport", WorkingDir: runtime.Setup.ProjectDirectory, Oneoff: "false", State: "running", Running: healthy, StartedAt: time.Now(), Path: "/transport"})
		}
		return original(ctx, command)
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err != nil {
		t.Fatalf("journal-only outage fenced healthy admission: %v", err)
	}
	healthy = false
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("failed transport dependency did not fence admission")
	}
	healthy = true
	gateway.NetworkMode = "service:journal"
	plan.Replicas.Model.Services[runtime.Setup.GatewayService] = gateway
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("journal also owning transport namespace was excluded")
	}
	gateway.NetworkMode = ""
	gateway.Environment["CF_ENFORCEMENT_ADDRESS"] = "journal:50051"
	gateway.Environment["AUDIT_JOURNAL_ADDRESS"] = "journal:8081"
	gateway.JournalOnlyDependency = replicaJournalOnlyDependency(gateway)
	plan.Replicas.Model.Services[runtime.Setup.GatewayService] = gateway
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("journal also hosting CF was excluded")
	}
	gateway.Environment["CF_ENFORCEMENT_ADDRESS"] = "transport:50051"
	gateway.JournalOnlyDependency = replicaJournalOnlyDependency(gateway)
	plan.Replicas.Model.Services[runtime.Setup.GatewayService] = gateway
	for name := range plan.Replicas.ReplicaSources {
		app := plan.Replicas.Model.Services[name]
		app.DependsOn = map[string]ComposeDependency{"journal": {Condition: "service_started"}}
		plan.Replicas.Model.Services[name] = app
		break
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("explicit application dependency on journal was excluded")
	}
}

func TestEnvoyGatewayAndMCPBackendsBecomeReadyBeforeCallersRelease(t *testing.T) {
	for _, scenario := range []string{"ready", "cancel", "proof-change"} {
		t.Run(scenario, func(t *testing.T) {
			runtime, plan, _ := replicaRuntimeFixture(t)
			passive := map[string]bool{runtime.Setup.GatewayService: true}
			targetID := ""
			for index, service := range materialSortedNames(plan.Replicas.Startup) {
				if plan.Workloads[service].Environment["MCP_SERVER_ID"] != "" {
					passive[service] = true
					if targetID == "" {
						targetID = fmt.Sprintf("%064x", index+1)
					}
				}
			}
			if len(passive) != 4 {
				t.Fatal("fixture did not retain all three declared MCP replicas and gateway")
			}
			control := filepath.Join(runtime.Setup.OutputDirectory, "control", "control.json")
			if err := os.MkdirAll(filepath.Dir(control), 0755); err != nil {
				t.Fatal(err)
			}
			revoked := []byte(`{"revoked":true}`)
			if err := os.WriteFile(control, revoked, 0600); err != nil {
				t.Fatal(err)
			}
			original := runtime.run
			observations := 0
			waited := false
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
				raw, err := original(ctx, cmd)
				if cmd.Args[0] == "container" {
					observations++
					if observations > 1 {
						waited = true
						for service, fence := range plan.Replicas.Startup {
							_, err := os.Stat(filepath.Join(fence.ControlDirectory, "ready"))
							if passive[service] && err != nil {
								t.Fatalf("passive MCP/gateway was not released before readiness: %s", service)
							}
							if !passive[service] && !os.IsNotExist(err) {
								t.Fatalf("caller %s released before MCP/gateway readiness", service)
							}
						}
						actual, err := os.ReadFile(control)
						if err != nil || string(actual) != string(revoked) {
							t.Fatal("startup staging changed revoked business admission")
						}
						if scenario == "cancel" {
							cancel()
						}
						if scenario == "cancel" || (scenario == "ready" && observations == 2) {
							raw = []byte(strings.ReplaceAll(string(raw), `"health":"healthy"`, `"health":"starting"`))
						}
					}
				}
				if scenario == "proof-change" && observations > 1 && cmd.Args[0] == "exec" && cmd.Args[1] == targetID {
					lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
					lines[3] = "00000000-0000-4000-8000-999999999999"
					raw = []byte(strings.Join(lines, "\n") + "\n")
				}
				return raw, err
			}
			err := runtime.StageReplicaFences(ctx, plan)
			if !waited {
				t.Fatalf("Envoy MCP/gateway readiness was never staged separately: %v", err)
			}
			if scenario == "ready" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("failed passive startup stage succeeded")
			}
			for service, fence := range plan.Replicas.Startup {
				_, observed := os.Stat(filepath.Join(fence.ControlDirectory, "ready"))
				if scenario == "ready" && observed != nil {
					t.Fatalf("ready caller was not released: %s", service)
				}
				if scenario != "ready" && !passive[service] && !os.IsNotExist(observed) {
					t.Fatalf("failed passive stage released caller: %s", service)
				}
			}
		})
	}
}
