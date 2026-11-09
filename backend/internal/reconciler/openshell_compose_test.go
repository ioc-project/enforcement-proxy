// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestOpenShellComposeValuesDecodeOnceWithoutChangingSource(t *testing.T) {
	original := ComposeService{
		Entrypoint:  []string{"/bin/sh", "-c", `echo $${PORT}`},
		Command:     []string{`literal$$value$$$$end`, `$PORT`},
		Healthcheck: &ComposeHealthcheck{Test: []string{"CMD-SHELL", `test "$${PORT}" = 8080`}},
		Environment: map[string]string{"PORT": "8080", "SECRET": "literal$$value$$$$end"},
	}
	decoded := openShellComposeValues(original)
	if decoded.Entrypoint[2] != `echo ${PORT}` || decoded.Command[0] != `literal$value$$end` || decoded.Command[1] != `$PORT` || decoded.Environment["SECRET"] != `literal$value$$end` {
		t.Fatalf("literal dollars were not decoded exactly once: %#v", decoded)
	}
	probe := exec.Command("/bin/sh", "-c", decoded.Healthcheck.Test[1])
	probe.Env = []string{"PORT=" + decoded.Environment["PORT"]}
	if output, err := probe.CombinedOutput(); err != nil {
		t.Fatalf("native healthcheck failed: %v: %s", err, output)
	}
	if original.Healthcheck.Test[1] != `test "$${PORT}" = 8080` || original.Command[0] != `literal$$value$$$$end` || original.Entrypoint[2] != `echo $${PORT}` || original.Environment["SECRET"] != `literal$$value$$$$end` {
		t.Fatal("decoding mutated the source Compose model")
	}
	for _, values := range [][]string{nil, {}} {
		service := openShellComposeValues(ComposeService{Entrypoint: values, Command: values})
		if !reflect.DeepEqual(service.Entrypoint, values) || !reflect.DeepEqual(service.Command, values) {
			t.Fatal("lost nil versus explicit empty command semantics")
		}
	}
}

func TestOpenShellModelDecodesOnlyComposeBeforeImageInheritance(t *testing.T) {
	ids, model, opts, _ := openShellFixture(t)
	worker := model.Services["worker"]
	worker.Entrypoint, worker.Command, worker.Healthcheck = nil, nil, nil
	worker.Environment["SECRET"] = "literal$$value$$$$end"
	model.Services["worker"] = worker
	coordinator := model.Services["coordinator"]
	coordinator.Command = []string{`echo $${PORT}`}
	coordinator.Healthcheck.Test = []string{"CMD-SHELL", `test "$${PORT}" = 8080`}
	model.Services["coordinator"] = coordinator
	raw, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	for _, adapter := range []string{"openshell", "envoy", "shadi"} {
		t.Run(adapter, func(t *testing.T) {
			runtime := DockerRuntime{Setup: DockerSetup{Adapter: adapter, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"compose.yaml"}, GatewayService: opts.GatewayService}}
			runtime.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
				if command.Args[0] == "compose" {
					return raw, nil
				}
				if strings.Contains(strings.Join(command.Args, " "), ".Config.Healthcheck.Test") {
					return json.Marshal([]string{"CMD-SHELL", `test "$$" -gt 0`})
				}
				if slices.Contains(command.Args, "{{json .Config.Shell}}") {
					return []byte("null"), nil
				}
				return json.Marshal(map[string]any{"id": "sha256:" + strings.Repeat("a", 64), "os": "linux", "architecture": "arm64", "healthcheck": true,
					"entrypoint": []string{"/bin/sh", "-c", `echo $$`}, "command": []string{`literal$$image`}})
			}
			actual, _, err := runtime.Model(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if adapter != "openshell" {
				if actual.Services["coordinator"].Command[0] != `echo $${PORT}` || actual.Services["coordinator"].Healthcheck.Test[1] != `test "$${PORT}" = 8080` {
					t.Fatal("native decoding changed another Compose adapter")
				}
				return
			}
			if actual.Services["worker"].Environment["SECRET"] != "literal$value$$end" {
				t.Fatal("application environment kept Compose serialization escapes")
			}
			actual, err = runtime.ResolveOpenShellMetadata(context.Background(), ids, actual)
			if err != nil {
				t.Fatal(err)
			}
			worker := actual.Services["worker"]
			if worker.Entrypoint[2] != `echo $$` || !slices.Equal(worker.Command, []string{`literal$$image`}) || !slices.Equal(worker.Healthcheck.Test, []string{"CMD", "/bin/sh", "-c", `test "$$" -gt 0`}) {
				t.Fatal("image-derived values were incorrectly unescaped")
			}
			coordinator := actual.Services["coordinator"]
			if coordinator.Command[0] != `echo ${PORT}` || !slices.Equal(coordinator.Healthcheck.Test, []string{"CMD", "/bin/sh", "-c", `test "${PORT}" = 8080`}) {
				t.Fatal("explicit Compose commands were not decoded")
			}
		})
	}
}
