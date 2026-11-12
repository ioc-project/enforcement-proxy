// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"strings"
	"testing"
	"text/template"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/inspection"
)

func TestDockerInspectProjectionOmitsSecretsAndProducesValidMetadata(t *testing.T) {
	jsonValue := func(value any) (string, error) { raw, err := json.Marshal(value); return string(raw), err }
	projection, err := template.New("inspect").Option("missingkey=error").Funcs(template.FuncMap{"json": jsonValue}).Parse(inspection.Projection)
	if err != nil {
		t.Fatal(err)
	}
	metadata := map[string]any{
		"Id": strings.Repeat("1", 64), "Name": "/planner",
		"State": map[string]any{"Status": "running", "Error": "secret-state-error", "Health": map[string]any{"Status": "healthy", "Log": "secret-health-output"}},
		"Config": map[string]any{"Env": []string{"TOKEN=secret-environment"}, "Labels": map[string]string{
			"com.docker.compose.project": "travel-prod", "com.docker.compose.service": "planner-api",
			"com.docker.compose.project.working_dir": "/srv/travel", "com.docker.compose.project.config_files": "/srv/travel/compose.yaml",
			"com.docker.compose.oneoff": "False", "custom-token": "secret-label",
		}},
		"NetworkSettings": map[string]any{"Networks": map[string]any{
			"second": map[string]any{"NetworkID": "network-2", "EndpointID": "endpoint-2", "IPAddress": "172.21.0.2", "GlobalIPv6Address": "", "Aliases": []string{"planner"}},
			"first":  map[string]any{"NetworkID": "network-1", "EndpointID": "endpoint-1", "IPAddress": "172.20.0.2", "GlobalIPv6Address": "", "Aliases": []string{"planner"}},
		}},
	}
	var output strings.Builder
	if err := projection.Execute(&output, metadata); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "secret") {
		t.Fatal("projection leaked engine secrets")
	}
	var selected inspection.Record
	if err := json.Unmarshal([]byte(output.String()), &selected); err != nil {
		t.Fatal(err)
	}
	if len(selected.Networks) != 2 || selected.Networks[0].Name != "first" || selected.Errored == nil || !*selected.Errored {
		t.Fatalf("projection lost selected network or error metadata: %#v", selected)
	}
	delete(metadata["State"].(map[string]any), "Health")
	metadata["State"].(map[string]any)["Status"] = "created"
	output.Reset()
	if err := projection.Execute(&output, metadata); err != nil {
		t.Fatalf("created container without healthcheck broke inventory projection: %v", err)
	}
	if err := json.Unmarshal([]byte(output.String()), &selected); err != nil || selected.Health != "" || selected.State != "created" {
		t.Fatalf("missing health metadata was not represented accurately: %v", err)
	}
}
