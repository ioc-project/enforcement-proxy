// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDockerManifestValidatesIsolationAndExplicitAdapters(t *testing.T) {
	_, _, opts := httpFixture(t)
	setup := DockerSetup{Bootstrap: "posix", Version: 1, Adapter: "envoy", Installation: "one", Project: "one", ProjectDirectory: opts.OutputDirectory, Files: []string{filepath.Join(opts.OutputDirectory, "compose.yaml")}, IdentityFile: filepath.Join(opts.OutputDirectory, "ids.json"), OutputDirectory: filepath.Join(opts.OutputDirectory, "state-one"), GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444}
	path := filepath.Join(opts.OutputDirectory, "setup.json")
	write := func(value any) {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(setup)
	configs, err := LoadDockerInstallations(path)
	if err != nil || len(configs) != 1 || configs[0].Adapter != "envoy" || configs[0].Version != 1 {
		t.Fatalf("explicit setup: %v %#v", err, configs)
	}
	for _, missing := range []string{"version", "adapter"} {
		raw, _ := json.Marshal(setup)
		var fields map[string]any
		_ = json.Unmarshal(raw, &fields)
		delete(fields, missing)
		write(fields)
		if _, err = LoadDockerInstallations(path); err == nil {
			t.Fatalf("missing explicit %s accepted", missing)
		}
	}
	second := setup
	second.Installation = "two"
	second.Adapter = "shadi"
	second.Project = "two"
	second.OutputDirectory = filepath.Join(opts.OutputDirectory, "state-two")
	write(map[string]any{"version": 1, "installations": []DockerSetup{setup, second}})
	if configs, err = LoadDockerInstallations(path); err != nil || len(configs) != 2 {
		t.Fatalf("multi MAS: %v", err)
	}
	for _, change := range []string{"id", "project", "state", "nested", "adapter", "version"} {
		t.Run(change, func(t *testing.T) {
			bad := second
			switch change {
			case "project":
				bad.Project = setup.Project
			case "id":
				bad.Installation = setup.Installation
			case "state":
				bad.OutputDirectory = setup.OutputDirectory
			case "nested":
				bad.OutputDirectory = filepath.Join(setup.OutputDirectory, "child")
			case "adapter":
				bad.Adapter = "automatic-magic"
			case "version":
				bad.Version = 2
			}
			write(map[string]any{"version": 1, "installations": []DockerSetup{setup, bad}})
			if _, err = LoadDockerInstallations(path); err == nil {
				t.Fatal("ambiguous installation accepted")
			}
		})
	}
}

func TestDockerManifestRejectsDuplicateKeysAndTrailingDocuments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "setup.json")
	for _, raw := range []string{`{"version":1,"version":2,"installations":[]}`, `{"version":1,"installations":[]} {}`, `{"version":2,"installations":[]}`, `{"version":1,"installations":null}`, `{"version":1,"installations":[],"extra":true}`} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadDockerInstallations(path); err == nil {
			t.Fatalf("invalid manifest accepted: %s", raw)
		}
	}
}
