// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	dockerruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime/observation"
)

func replicaModelFixture(t *testing.T) (declaration.IdentityConfig, planmodel.ComposeModel, planmodel.ReplicaOptions) {
	t.Helper()
	two := 2
	three := 3
	ids := declaration.IdentityConfig{Workspace: "default", MASID: "declared-mas", Workloads: []declaration.WorkloadIdentity{{Reference: "compose:project/service:caller", Kind: declaration.AgentResource, AgentID: "declared-agent"}, {Reference: "compose:project/service:tools", Kind: declaration.MCPResource, MCPServerID: "declared-tools"}}}
	service := func() planmodel.ComposeService {
		return planmodel.ComposeService{Image: "image:selected", ImageID: "sha256:" + strings.Repeat("a", 64), Entrypoint: []string{"/app/server"}, Environment: map[string]string{}}
	}
	caller := service()
	caller.Scale = &two
	caller.Environment["MCP_SERVER_URL"] = "http://tools:8001/mcp"
	tool := service()
	tool.Deploy.Replicas = &three
	model := planmodel.ComposeModel{Name: "project", Services: map[string]planmodel.ComposeService{"caller": caller, "tools": tool, "gateway": service()}}
	return ids, model, planmodel.ReplicaOptions{Bootstrap: "posix", Installation: "installation", Epoch: "epoch", OutputDirectory: t.TempDir(), GatewayService: "gateway"}
}

func buildReplicaFixture(t *testing.T) (planmodel.HTTPPlan, configuration.DockerSetup) {
	t.Helper()
	ids, model, options := replicaModelFixture(t)
	exp, err := planmodel.ExpandDockerReplicas(ids, model, options)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planmodel.BuildHTTPPlan(ids, exp.Model, planmodel.EnvoyOptions{ReplicaSources: exp.ReplicaSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444})
	if err != nil {
		t.Fatal(err)
	}
	plan.Replicas = exp
	plan.ComposeOverride, err = planmodel.MergeReplicaOverride(plan, exp, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	return plan, configuration.DockerSetup{Version: 1, Adapter: "envoy", Bootstrap: "posix", Installation: options.Installation, Project: "project", ProjectDirectory: options.OutputDirectory, Files: []string{filepath.Join(options.OutputDirectory, "compose.yaml")}, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444}
}

func TestDockerReplicaKernelProcessIdentity(t *testing.T) {
	id := strings.Repeat("a", 64)
	raw := replicaProcessOutput(id, "42")
	receipt, err := observation.ParseStartupIdentity(raw, id)
	if err != nil || receipt.Ticks != "42" {
		t.Fatal("kernel PID 1 start time was not selected")
	}
	if _, err := observation.ParseStartupIdentity([]byte("application-asserted\n1 (sh) S\n"), id); err == nil {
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

func replicaRuntimeFixture(t *testing.T) (*dockerruntime.DockerRuntime, planmodel.HTTPPlan, map[string]string) {
	t.Helper()
	plan, setup := buildReplicaFixture(t)
	return replicaRuntimePlanFixture(t, plan, setup)
}

func replicaRuntimePlanFixture(t *testing.T, plan planmodel.HTTPPlan, setup configuration.DockerSetup) (*dockerruntime.DockerRuntime, planmodel.HTTPPlan, map[string]string) {
	t.Helper()
	ticks := map[string]string{}
	items := []observation.Inspection{}
	index := 0
	configFiles := slices.Clone(setup.Files)
	for _, file := range plan.Replicas.ComposeFiles {
		configFiles = append(configFiles, filepath.Join(setup.OutputDirectory, "generations", plan.Generation, file))
	}
	configFiles = append(configFiles, filepath.Join(setup.OutputDirectory, "generations", plan.Generation, "compose.override.json"))
	for _, service := range contract.SortedNames(plan.Replicas.Startup) {
		index++
		id := fmt.Sprintf("%064x", index)
		ticks[id] = "12345"
		yes, no := true, false
		privatePIDMode := ""
		processTmpfs := planmodel.ReplicaProcessTmpfsOptions
		item := observation.Inspection{ID: id, ImageID: plan.Replicas.Model.Services[service].ImageID, Project: setup.Project, Service: service, WorkingDir: setup.ProjectDirectory, ConfigFiles: strings.Join(configFiles, ","), Oneoff: "false", State: "running", Running: &yes, Health: "healthy", Errored: &no, StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), NetworkMode: "project_default", PIDMode: &privatePIDMode, StartupTmpfs: &processTmpfs, TmpfsTargets: []string{planmodel.ReplicaProcessDirectory}, Networks: []docker.Network{{Name: "project_default", IPAddress: "10.0.0.2"}}, Path: "/bin/sh", Args: []string{"/ioc-startup/start.sh"}}
		want := plan.Workloads[service]
		if service == setup.GatewayService && plan.SHADi != nil {
			want = plan.SHADi.Verifier
		} else if service == setup.GatewayService {
			want.Volumes = []planmodel.VolumeMount{{Type: "bind", Source: filepath.Join(setup.OutputDirectory, "generations", plan.Generation, "envoy"), Target: "/etc/envoy", ReadOnly: true}, {Type: "bind", Source: filepath.Join(setup.OutputDirectory, "control"), Target: "/etc/ioc/control", ReadOnly: true}}
		}
		for key, value := range want.Environment {
			item.Environment = append(item.Environment, key+"="+value)
		}
		for _, mount := range append(want.Volumes, dockerruntime.ReplicaFenceMounts(plan, service)...) {
			rw := !mount.ReadOnly
			item.Mounts = append(item.Mounts, observation.Mount{Type: mount.Type, Source: mount.Source, Target: mount.Target, RW: &rw})
		}
		items = append(items, item)
	}
	runtime := &dockerruntime.DockerRuntime{Setup: setup}
	runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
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
			if len(command.Args) != 5 || command.Args[2] != "/bin/sh" || command.Args[3] != "-c" || command.Args[4] != observation.ProcessIdentityCommand {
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
	first := contract.SortedNames(plan.Replicas.Startup)[0]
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
	gateway.DependsOn = map[string]planmodel.ComposeDependency{"plugin": {Condition: "service_completed_successfully"}, "core": {Condition: "service_started"}}
	plan.Replicas.Model.Services["gateway"] = gateway
	plan.Replicas.Model.Services["plugin"] = planmodel.ComposeService{ImageID: "sha256:" + strings.Repeat("c", 64), Entrypoint: []string{"/dependency"}}
	plan.Replicas.Model.Services["core"] = planmodel.ComposeService{ImageID: "sha256:" + strings.Repeat("c", 64), Entrypoint: []string{"/dependency"}, DependsOn: map[string]planmodel.ComposeDependency{"database": {Condition: "service_healthy"}}}
	plan.Replicas.Model.Services["database"] = planmodel.ComposeService{ImageID: "sha256:" + strings.Repeat("c", 64), Entrypoint: []string{"/dependency"}}
	calls := []string{}
	selected := []string{}
	runtime := &dockerruntime.DockerRuntime{Setup: setup}
	runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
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
					ids = append(ids, contract.ShortHash(name)+contract.ShortHash(name))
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
				raw, _ := json.Marshal(observation.DependencyObservation{ID: contract.ShortHash(name) + contract.ShortHash(name), ImageID: "sha256:" + strings.Repeat("c", 64), Path: "/dependency", StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Project: setup.Project, Service: name, WorkingDir: setup.ProjectDirectory, Oneoff: "false", State: state, Health: health, Running: running, ExitCode: 0})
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
	external.DependsOn["gateway"] = planmodel.ComposeDependency{Condition: "service_started"}
	plan.Replicas.Model.Services["core"] = external
	if _, err := observation.DependencyRequirements(plan.Replicas); err == nil {
		t.Fatal("external dependency back-edge can deadlock fenced startup")
	}
}

func TestDockerReplicaDependencyClosureIncludesNamespaceAndRejectsStaleCompletedGuard(t *testing.T) {
	plan, setup := buildReplicaFixture(t)
	image := "sha256:" + strings.Repeat("c", 64)
	gateway := plan.Replicas.Model.Services["gateway"]
	gateway.NetworkMode = "service:namespace-anchor"
	gateway.DependsOn = map[string]planmodel.ComposeDependency{"guard": {Condition: "service_completed_successfully"}}
	plan.Replicas.Model.Services["gateway"] = gateway
	plan.Replicas.Model.Services["namespace-anchor"] = planmodel.ComposeService{ImageID: image, Entrypoint: []string{"/anchor"}}
	plan.Replicas.Model.Services["guard"] = planmodel.ComposeService{ImageID: image, Entrypoint: []string{"/guard"}, NetworkMode: "service:namespace-anchor"}
	requirements, err := observation.DependencyRequirements(plan.Replicas)
	if err != nil {
		t.Fatal(err)
	}
	if requirements["namespace-anchor"] != "service_started" || requirements["guard"] != "service_completed_successfully" {
		t.Fatal("implicit namespace or completed guard precondition was dropped")
	}
	anchorID, guardID := strings.Repeat("c", 64), strings.Repeat("d", 64)
	started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	observed := []observation.DependencyObservation{{ID: anchorID, ImageID: image, Project: setup.Project, Service: "namespace-anchor", WorkingDir: setup.ProjectDirectory, Oneoff: "false", State: "running", Running: true, StartedAt: started, Path: "/anchor"}, {ID: guardID, ImageID: image, Project: setup.Project, Service: "guard", WorkingDir: setup.ProjectDirectory, Oneoff: "false", State: "exited", ExitCode: 0, StartedAt: started.Add(time.Second), NetworkMode: "container:" + anchorID, Path: "/guard"}}
	runtime := &dockerruntime.DockerRuntime{Setup: setup}
	runtime.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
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
	if err := runtime.VerifyReplicaDependencies(context.Background(), plan, requirements); err != nil {
		t.Fatal(err)
	}
	observed[0].StartedAt = started.Add(2 * time.Second)
	if err := runtime.VerifyReplicaDependencies(context.Background(), plan, requirements); err == nil {
		t.Fatal("old completed guard was accepted for a replacement namespace process")
	}
}

func TestSHADiReceiversAndBackendsBecomeReadyBeforeSendersRelease(t *testing.T) {
	for _, failure := range []string{"none", "cancel", "namespace-change"} {
		fail := failure != "none"
		t.Run(failure, func(t *testing.T) {
			runtime, plan := shadiStagedRuntimeFixture(t)
			receiver, backend, sender := "worker-host", "worker", "planner-host"
			original := runtime.Executor
			observations := 0
			sawReceiverStage := false
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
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

func TestEnvoyGatewayAndMCPBackendsBecomeReadyBeforeCallersRelease(t *testing.T) {
	for _, scenario := range []string{"ready", "cancel", "proof-change"} {
		t.Run(scenario, func(t *testing.T) {
			runtime, plan, _ := replicaRuntimeFixture(t)
			passive := map[string]bool{runtime.Setup.GatewayService: true}
			targetID := ""
			for index, service := range contract.SortedNames(plan.Replicas.Startup) {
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
			original := runtime.Executor
			observations := 0
			waited := false
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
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

func replicaPIDProof(hostname, ticks, namespace string) []byte {
	stat := strings.Split(string(replicaProcessOutput(strings.Repeat("a", 64), ticks)), "\n")[1]
	return []byte(hostname + "\n" + stat + "\n" + namespace + "\n00000000-0000-4000-8000-000000000001\n")
}

func TestDockerStartupProofAllowsSharedNetworkHostnameWithPrivatePIDNamespace(t *testing.T) {
	id := strings.Repeat("a", 64)
	raw := replicaPIDProof("namespace-anchor", "42", "pid:[4026532999]")
	receipt, err := observation.ParseStartupIdentity(raw, id)
	if err != nil {
		t.Fatalf("private PID namespace rejected an inherited network-owner hostname: %v", err)
	}
	receipt.Epoch, receipt.Generation = "epoch", "generation"
	fields := strings.Fields(observation.ReceiptLine(receipt))
	if len(fields) != 7 || fields[2] != "namespace-anchor" || fields[3] != "42" || fields[4] != id || fields[5] != "pid:[4026532999]" || fields[6] != "00000000-0000-4000-8000-000000000001" {
		t.Fatalf("receipt lost physical bindings: %v", fields)
	}
	for _, ns := range []string{"", "pid:[0]", "pid:[-1]", "pid:[0001]", "pid:[1] extra", "net:[42]", "pid:[18446744073709551616]"} {
		if _, err := observation.ParseStartupIdentity(replicaPIDProof("namespace-anchor", "42", ns), id); err == nil {
			t.Fatalf("invalid PID namespace accepted: %q", ns)
		}
	}
	old := strings.Join(strings.Split(string(raw), "\n")[:2], "\n") + "\n"
	if _, err := observation.ParseStartupIdentity([]byte(old), id); err == nil {
		t.Fatal("hostname/ticks-only proof accepted")
	}
}

func TestDockerReplicaPIDNamespaceReplacementCannotRefreshGrant(t *testing.T) {
	runtime, plan, _ := replicaRuntimeFixture(t)
	original := runtime.Executor
	changed := false
	runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
		raw, err := original(ctx, cmd)
		if cmd.Args[0] == "exec" && cmd.Args[1] == strings.Repeat("0", 63)+"1" {
			ns := "pid:[4026532999]"
			if changed {
				ns = "pid:[4026533000]"
			}
			return replicaPIDProof("namespace-anchor", "12345", ns), err
		}
		return raw, err
	}
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	first := contract.SortedNames(plan.Replicas.Startup)[0]
	path := filepath.Join(plan.Replicas.Startup[first].ControlDirectory, "ready")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed = true
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("replacement PID namespace reused readiness with unchanged ticks and hostname")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatal("renewal rewrote an old grant")
	}
}

func TestDockerReplicaStartupRejectsSharedPIDModesBeforeRelease(t *testing.T) {
	for _, mode := range []string{"host", "container:" + strings.Repeat("f", 64), "missing"} {
		t.Run(mode, func(t *testing.T) {
			runtime, plan, _ := replicaRuntimeFixture(t)
			original := runtime.Executor
			executed := false
			runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
				raw, err := original(ctx, cmd)
				if cmd.Args[0] == "container" {
					var out strings.Builder
					for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
						var item map[string]any
						if err := json.Unmarshal([]byte(line), &item); err != nil {
							t.Fatal(err)
						}
						if mode == "missing" {
							delete(item, "pid_mode")
						} else {
							item["pid_mode"] = mode
						}
						encoded, _ := json.Marshal(item)
						out.Write(encoded)
						out.WriteByte('\n')
					}
					return []byte(out.String()), err
				}
				if cmd.Args[0] == "exec" {
					executed = true
				}
				return raw, err
			}
			if err := runtime.StageReplicaFences(context.Background(), plan); err == nil || executed {
				t.Fatal("shared PID namespace reached startup release")
			}
			for _, f := range plan.Replicas.Startup {
				if _, err := os.Stat(filepath.Join(f.ControlDirectory, "ready")); !os.IsNotExist(err) {
					t.Fatal("unsupported PID mode published readiness")
				}
			}
		})
	}
}

func TestDockerReplicaStartupRejectsDuplicatePIDNamespaces(t *testing.T) {
	runtime, plan, _ := replicaRuntimeFixture(t)
	original := runtime.Executor
	runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
		raw, err := original(ctx, cmd)
		if cmd.Args[0] == "exec" {
			return replicaPIDProof("shared-hostname", "42", "pid:[4026532999]"), err
		}
		return raw, err
	}
	if err := runtime.StageReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("distinct physical members shared one PID namespace")
	}
	for _, f := range plan.Replicas.Startup {
		if _, err := os.Stat(filepath.Join(f.ControlDirectory, "ready")); !os.IsNotExist(err) {
			t.Fatal("ambiguous namespace published readiness")
		}
	}
}

func TestDockerReplicaGrantCannotBeReplayedAcrossMembers(t *testing.T) {
	runtime, plan, _ := replicaRuntimeFixture(t)
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	names := contract.SortedNames(plan.Replicas.Startup)
	a, b := plan.Replicas.Startup[names[0]], plan.Replicas.Startup[names[1]]
	raw, err := os.ReadFile(filepath.Join(a.ControlDirectory, "ready"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.ControlDirectory, "ready"), raw, 0644); err != nil {
		t.Fatal(err)
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("copied member grant accepted")
	}
}

func TestDockerReplicaStartupQualifiesActualTmpfsAndKernelProofSources(t *testing.T) {
	for _, kind := range []string{"wrong-flags", "missing-target", "volume-for-nonce", "second-tmpfs-api", "bind-over-proc", "tmpfs-over-proc", "tmpfs-over-startup", "bind-over-hostname"} {
		t.Run(kind, func(t *testing.T) {
			runtime, plan, _ := replicaRuntimeFixture(t)
			if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
				t.Fatal(err)
			}
			original := runtime.Executor
			runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
				raw, err := original(ctx, cmd)
				if cmd.Args[0] != "container" {
					return raw, err
				}
				var out strings.Builder
				for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
					var item map[string]any
					if err := json.Unmarshal([]byte(line), &item); err != nil {
						t.Fatal(err)
					}
					switch kind {
					case "wrong-flags":
						item["startup_tmpfs"] = "rw,size=4096,mode=1777"
					case "missing-target":
						item["tmpfs_targets"] = []string{}
					case "volume-for-nonce":
						item["mounts"] = append(item["mounts"].([]any), map[string]any{"type": "volume", "source": "shared-persistent", "target": planmodel.ReplicaProcessDirectory, "rw": true})
					case "second-tmpfs-api":
						item["mounts"] = append(item["mounts"].([]any), map[string]any{"type": "tmpfs", "source": "", "target": planmodel.ReplicaProcessDirectory, "rw": true})
					case "bind-over-proc":
						item["mounts"] = append(item["mounts"].([]any), map[string]any{"type": "bind", "source": "/fake-uuid", "target": "/proc/sys/kernel/random/uuid", "rw": false})
					case "bind-over-hostname":
						item["mounts"] = append(item["mounts"].([]any), map[string]any{"type": "bind", "source": "/fake-hostname", "target": "/etc/hostname", "rw": false})
					case "tmpfs-over-proc":
						item["tmpfs_targets"] = []string{planmodel.ReplicaProcessDirectory, "/proc"}
					case "tmpfs-over-startup":
						item["tmpfs_targets"] = []string{planmodel.ReplicaProcessDirectory, "/ioc-startup"}
					}
					encoded, _ := json.Marshal(item)
					out.Write(encoded)
					out.WriteByte('\n')
				}
				return []byte(out.String()), err
			}
			if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
				t.Fatal("tampered process nonce or kernel identity source renewed readiness")
			}
		})
	}
}

func shadiStagedRuntimeFixture(t *testing.T) (*dockerruntime.DockerRuntime, planmodel.HTTPPlan) {
	t.Helper()
	ids, model, options := shadiFixture(t)
	planner := model.Services["planner"]
	planner.Environment["SHADI_RECEIVER_SERVICE"] = "planner-receiver"
	model.Services["planner"] = planner
	model.Services["planner-receiver"] = planmodel.ComposeService{Environment: map[string]string{"HOST_ROLE": "http-executor", "HOST_EXECUTOR_URL": "http://planner:8000/shadi/execute"}}
	for name, service := range model.Services {
		service.Image = "qualified:fixture"
		service.ImageID = "sha256:" + strings.Repeat("a", 64)
		service.Entrypoint = []string{"/app/server"}
		model.Services[name] = service
	}
	if err := os.MkdirAll(options.OutputDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	expansion, err := planmodel.ExpandDockerReplicas(ids, model, planmodel.ReplicaOptions{Bootstrap: "posix", Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: options.VerifierService})
	if err != nil {
		t.Fatal(err)
	}
	options.ReplicaSources, options.ReplicaHosts = expansion.ReplicaSources, expansion.HostSources
	plan, err := planmodel.BuildSHADiPlan(ids, expansion.Model, options)
	if err != nil {
		t.Fatal(err)
	}
	plan.Replicas = expansion
	plan.ComposeOverride, err = planmodel.MergeReplicaOverride(plan, expansion, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	setup := configuration.DockerSetup{Version: 1, Adapter: "shadi", Bootstrap: "posix", Installation: options.Installation, Project: model.Name, ProjectDirectory: options.OutputDirectory, Files: []string{filepath.Join(options.OutputDirectory, "compose.yaml")}, OutputDirectory: options.OutputDirectory, GatewayService: options.VerifierService, GatewayHost: options.VerifierHost, ListenerPort: options.ListenerPort}
	runtime, plan, _ := replicaRuntimePlanFixture(t, plan, setup)
	return runtime, plan
}

func TestSHADiMCPDiscoveryIPCBecomesReadyBeforeReceiverApplications(t *testing.T) {
	for _, scenario := range []string{"ready", "client-not-ready", "receiver-proof-change"} {
		t.Run(scenario, func(t *testing.T) {
			runtime, plan := shadiStagedRuntimeFixture(t)
			phases := [][]string{{"verifier", "tools"}, {"tools-host"}, {"planner-mcp"}, {"planner-receiver", "planner", "worker-host", "worker"}, {"planner-host"}}
			control := filepath.Join(runtime.Setup.OutputDirectory, "control", "control.json")
			if err := os.MkdirAll(filepath.Dir(control), 0755); err != nil {
				t.Fatal(err)
			}
			revoked := []byte(`{"revoked":true}`)
			if err := os.WriteFile(control, revoked, 0600); err != nil {
				t.Fatal(err)
			}
			proofID := ""
			for i, name := range contract.SortedNames(plan.Replicas.Startup) {
				if name == "planner" {
					proofID = fmt.Sprintf("%064x", i+1)
				}
			}
			original := runtime.Executor
			phase := -1
			observed := []int{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime.Executor = func(ctx context.Context, cmd docker.Command) ([]byte, error) {
				raw, err := original(ctx, cmd)
				if cmd.Args[0] == "container" {
					current := -1
					for i, services := range phases {
						complete := true
						for _, service := range services {
							if _, err := os.Stat(filepath.Join(plan.Replicas.Startup[service].ControlDirectory, "ready")); err != nil {
								complete = false
							}
						}
						if !complete {
							break
						}
						current = i
					}
					for i := current + 1; i < len(phases); i++ {
						for _, service := range phases[i] {
							if _, err := os.Stat(filepath.Join(plan.Replicas.Startup[service].ControlDirectory, "ready")); !os.IsNotExist(err) {
								t.Fatalf("phase %d service %s released before prior phase was qualified", i, service)
							}
						}
					}
					if current >= 0 {
						if current > phase {
							phase = current
							observed = append(observed, current)
						}
						actual, err := os.ReadFile(control)
						if err != nil || string(actual) != string(revoked) {
							t.Fatal("startup stage changed revoked business admission")
						}
						if scenario == "client-not-ready" && phase == 2 {
							cancel()
							raw = []byte(strings.ReplaceAll(string(raw), `"health":"healthy"`, `"health":"starting"`))
						}
					}
				}
				if scenario == "receiver-proof-change" && phase == 3 && cmd.Args[0] == "exec" && cmd.Args[1] == proofID {
					lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
					lines[3] = "00000000-0000-4000-8000-999999999999"
					raw = []byte(strings.Join(lines, "\n") + "\n")
				}
				return raw, err
			}
			err := runtime.StageReplicaFences(ctx, plan)
			if scenario == "ready" {
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(observed, []int{0, 1, 2, 3}) {
					t.Fatalf("bootstrap readiness phases=%v", observed)
				}
				for _, service := range phases[4] {
					if _, err := os.Stat(filepath.Join(plan.Replicas.Startup[service].ControlDirectory, "ready")); err != nil {
						t.Fatal("sender not released after all passive stages")
					}
				}
			} else {
				if err == nil {
					t.Fatal("failed IPC/application readiness stage released senders")
				}
				for _, service := range phases[4] {
					if _, err := os.Stat(filepath.Join(plan.Replicas.Startup[service].ControlDirectory, "ready")); !os.IsNotExist(err) {
						t.Fatal("sender released despite earlier stage failure")
					}
				}
				if scenario == "client-not-ready" {
					if _, err := os.Stat(filepath.Join(plan.Replicas.Startup["planner"].ControlDirectory, "ready")); !os.IsNotExist(err) {
						t.Fatal("application released before its native MCP IPC host")
					}
				}
			}
		})
	}
}

func TestDockerReplicaNativeSourceFragmentsAreOrderedAndPartOfExactProvenance(t *testing.T) {
	plan, setup := buildReplicaFixture(t)
	plan.Replicas.ComposeFiles = []string{"replica-source-000.yaml", "replica-source-001.yaml"}
	runtime, plan, _ := replicaRuntimePlanFixture(t, plan, setup)
	original := runtime.Executor
	observed := false
	runtime.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
		if command.Args[0] == "compose" {
			var files []string
			for i, value := range command.Args {
				if value == "-f" {
					files = append(files, command.Args[i+1])
				}
			}
			expected := slices.Clone(setup.Files)
			for _, file := range plan.Replicas.ComposeFiles {
				expected = append(expected, filepath.Join(setup.OutputDirectory, "generations", plan.Generation, file))
			}
			expected = append(expected, filepath.Join(setup.OutputDirectory, "generations", plan.Generation, "compose.override.json"))
			if !slices.Equal(files, expected) {
				t.Fatalf("native source fragment order changed: %v", files)
			}
			observed = true
		}
		return original(ctx, command)
	}
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if !observed {
		t.Fatal("did not query scoped physical services")
	}
	prior := runtime.Executor
	runtime.Executor = func(ctx context.Context, command docker.Command) ([]byte, error) {
		raw, err := prior(ctx, command)
		if command.Args[0] == "container" {
			raw = []byte(strings.ReplaceAll(string(raw), "replica-source-000.yaml", "replica-source-999.yaml"))
		}
		return raw, err
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("changed source inheritance provenance was accepted")
	}
}
