// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func shadiStagedRuntimeFixture(t *testing.T) (*DockerRuntime, HTTPPlan) {
	t.Helper()
	ids, model, options := shadiFixture(t)
	planner := model.Services["planner"]
	planner.Environment["SHADI_RECEIVER_SERVICE"] = "planner-receiver"
	model.Services["planner"] = planner
	model.Services["planner-receiver"] = ComposeService{Environment: map[string]string{"HOST_ROLE": "http-executor", "HOST_EXECUTOR_URL": "http://planner:8000/shadi/execute"}}
	for name, service := range model.Services {
		service.Image = "qualified:fixture"
		service.ImageID = "sha256:" + strings.Repeat("a", 64)
		service.Entrypoint = []string{"/app/server"}
		model.Services[name] = service
	}
	if err := os.MkdirAll(options.OutputDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	expansion, err := ExpandDockerReplicas(ids, model, ReplicaOptions{Bootstrap: "posix", Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: options.VerifierService})
	if err != nil {
		t.Fatal(err)
	}
	options.ReplicaSources, options.ReplicaHosts = expansion.ReplicaSources, expansion.HostSources
	plan, err := BuildSHADiPlan(ids, expansion.Model, options)
	if err != nil {
		t.Fatal(err)
	}
	plan.Replicas = expansion
	plan.ComposeOverride, err = MergeReplicaOverride(plan, expansion, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	setup := DockerSetup{Version: 1, Adapter: "shadi", Bootstrap: "posix", Installation: options.Installation, Project: model.Name, ProjectDirectory: options.OutputDirectory, Files: []string{filepath.Join(options.OutputDirectory, "compose.yaml")}, OutputDirectory: options.OutputDirectory, GatewayService: options.VerifierService, GatewayHost: options.VerifierHost, ListenerPort: options.ListenerPort}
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
			for i, name := range materialSortedNames(plan.Replicas.Startup) {
				if name == "planner" {
					proofID = fmt.Sprintf("%064x", i+1)
				}
			}
			original := runtime.run
			phase := -1
			observed := []int{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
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
