// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"text/template"
)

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
	runtime := DockerRuntime{Setup: DockerSetup{Project: "sample", GatewayService: "gateway", ProjectDirectory: t.TempDir()}}
	runtime.run = func(ctx context.Context, command dockerRuntimeCommand) ([]byte, error) {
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
	gateway.DependsOn = map[string]ComposeDependency{"guard": {Condition: "service_completed_successfully"}, "absent-optional-profile": {Required: &optional}}
	gateway.NetworkMode = "service:network-owner"
	model.Services["gateway"] = gateway
	model.Services["guard"] = ComposeService{Image: "guard-image", DependsOn: map[string]ComposeDependency{"database": {Condition: "service_healthy"}}}
	model.Services["database"] = ComposeService{Image: "database-image"}
	model.Services["network-owner"] = ComposeService{Image: "network-image"}
	model.Services["unrelated"] = ComposeService{Image: "must-not-inspect"}
	runtime := DockerRuntime{Setup: DockerSetup{Project: "sample", GatewayService: "gateway", ProjectDirectory: t.TempDir()}}
	runtime.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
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
		projection, err := template.New("image").Option("missingkey=error").Funcs(template.FuncMap{"json": func(value any) (string, error) { raw, err := json.Marshal(value); return string(raw), err }}).Parse(imageStartupProjection)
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
	runtime := DockerRuntime{Setup: DockerSetup{Project: "sample", GatewayService: "gateway"}}
	runtime.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) {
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
		probe *ComposeHealthcheck
		valid bool
	}{
		{"image", true, nil, true},
		{"compose", false, &ComposeHealthcheck{Test: []string{"CMD", "/app/ready"}}, true},
		{"disabled inherited", true, &ComposeHealthcheck{Disable: true}, false},
		{"explicit none", true, &ComposeHealthcheck{Test: []string{"NONE"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids, model, _ := httpFixture(t)
			for name, value := range model.Services {
				value.Image = "app-image"
				value.Healthcheck = tc.probe
				model.Services[name] = value
			}
			runtime := DockerRuntime{Setup: DockerSetup{Project: "sample", GatewayService: "gateway"}}
			runtime.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) {
				return json.Marshal(map[string]any{"id": "sha256:" + strings.Repeat("a", 64), "entrypoint": []string{"/app/start"}, "command": []string{}, "os": "linux", "architecture": "arm64", "healthcheck": tc.image})
			}
			_, err := runtime.ResolveReplicaMetadata(context.Background(), ids, model)
			if (err == nil) != tc.valid {
				t.Fatalf("effective readiness valid=%v err=%v", tc.valid, err)
			}
		})
	}
}
