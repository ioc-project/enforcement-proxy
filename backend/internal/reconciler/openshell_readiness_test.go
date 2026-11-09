// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestOpenShellReadinessPreservesImageShell(t *testing.T) {
	for _, test := range []struct {
		name    string
		shell   []string
		probe   []string
		want    []string
		healthy bool
	}{
		{"default shell", nil, []string{"CMD-SHELL", "false | true"}, []string{"CMD", "/bin/sh", "-c", "false | true"}, true},
		{"empty shell", []string{}, []string{"CMD-SHELL", "exit 0"}, []string{"CMD", "/bin/sh", "-c", "exit 0"}, true},
		{"pipefail denies", []string{"/bin/bash", "-o", "pipefail", "-c"}, []string{"CMD-SHELL", "false | true"}, []string{"CMD", "/bin/bash", "-o", "pipefail", "-c", "false | true"}, false},
		{"pipefail healthy", []string{"/bin/bash", "-o", "pipefail", "-c"}, []string{"CMD-SHELL", "true | true"}, []string{"CMD", "/bin/bash", "-o", "pipefail", "-c", "true | true"}, true},
		{"argument boundaries", []string{"/bin/bash", "-o", "pipefail", "-c"}, []string{"CMD-SHELL", `test "$0" = 'probe argument'`, "probe argument"}, []string{"CMD", "/bin/bash", "-o", "pipefail", "-c", `test "$0" = 'probe argument'`, "probe argument"}, true},
		{"exec bypasses shell", []string{"/nonexistent-shell"}, []string{"CMD", "/bin/sh", "-c", "exit 0"}, []string{"CMD", "/bin/sh", "-c", "exit 0"}, true},
	} {
		for _, inherited := range []bool{false, true} {
			origin := "compose"
			if inherited {
				origin = "image"
			}
			t.Run(test.name+"/"+origin, func(t *testing.T) {
				ids, model, opts, policy := openShellFixture(t)
				worker := model.Services["worker"]
				worker.Healthcheck = &ComposeHealthcheck{Test: slices.Clone(test.probe)}
				if inherited {
					worker.Healthcheck = nil
				}
				model.Services["worker"] = worker
				d := &DockerRuntime{Setup: DockerSetup{Adapter: "openshell", Project: model.Name, GatewayService: opts.GatewayService}}
				shellReads, executions := 0, 0
				d.run = func(ctx context.Context, command dockerRuntimeCommand) ([]byte, error) {
					a := command.Args
					switch {
					case slices.Contains(a, "{{json .Config.Healthcheck.Test}}"):
						return json.Marshal(test.probe)
					case slices.Contains(a, "{{json .Config.Shell}}"):
						shellReads++
						if a[len(a)-1] != worker.ImageID {
							t.Fatal("shell was not resolved from the pinned image")
						}
						return json.Marshal(test.shell)
					case a[0] == "image":
						return json.Marshal(map[string]any{"id": worker.ImageID, "os": "linux", "architecture": "arm64", "healthcheck": true,
							"entrypoint": []string{"/bin/sh"}, "command": []string{"-c", "exit 0"}})
					case a[0] == "exec":
						executions++
						argv := a[slices.Index(a, "--")+1:]
						if !slices.Equal(argv, test.want[1:]) {
							t.Fatalf("qualification changed probe arguments: %q", argv)
						}
						probe := exec.CommandContext(ctx, argv[0], argv[1:]...)
						probe.Env = []string{}
						return probe.CombinedOutput()
					default:
						return nil, errors.New("unexpected fixture command")
					}
				}
				resolved, err := d.ResolveOpenShellMetadata(context.Background(), ids, model)
				if err != nil {
					t.Fatal(err)
				}
				if !inherited && !slices.Equal(model.Services["worker"].Healthcheck.Test, test.probe) {
					t.Fatal("resolution mutated the Compose input")
				}
				plan, err := BuildOpenShellPlan(ids, resolved, opts, policy)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(plan.OpenShell.Sandboxes["worker-0"].Healthcheck, test.want) {
					t.Fatal("plan lost resolved shell arguments")
				}
				if (test.probe[0] == "CMD-SHELL" && shellReads != 1) || (test.probe[0] == "CMD" && shellReads != 0) {
					t.Fatal("exec-form healthcheck used image shell metadata")
				}
				r := openShellReceipt{ClientID: strings.Repeat("b", 64), Gateway: policy, Sandboxes: map[string]openShellSandbox{"worker-0": {Name: "worker"}}}
				err = d.checkOpenShellProbeGroup(context.Background(), plan, r, []string{"worker-0"})
				if (err == nil) != test.healthy || executions != 1 {
					t.Fatalf("qualification differs from shell exit status: %v (executions=%d)", err, executions)
				}
			})
		}
	}
}

func TestOpenShellReadinessRejectsInvalidImageShell(t *testing.T) {
	for _, raw := range []string{`{"unexpected":"shape"}`, `[""]`, `[1]`} {
		t.Run(raw, func(t *testing.T) {
			ids, model, opts, _ := openShellFixture(t)
			model.Services["worker"].Healthcheck.Test = []string{"CMD-SHELL", "exit 0"}
			d := &DockerRuntime{Setup: DockerSetup{Adapter: "openshell", Project: model.Name, GatewayService: opts.GatewayService}}
			d.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
				if slices.Contains(command.Args, "{{json .Config.Shell}}") {
					return []byte(raw), nil
				}
				return json.Marshal(map[string]any{"id": model.Services["worker"].ImageID, "os": "linux", "architecture": "arm64", "healthcheck": true})
			}
			if _, err := d.ResolveOpenShellMetadata(context.Background(), ids, model); err == nil || !strings.Contains(err.Error(), "invalid OpenShell image shell metadata") {
				t.Fatalf("invalid image shell was not rejected before planning: %v", err)
			}
		})
	}
}
