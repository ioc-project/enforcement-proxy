// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The shipped templates intentionally cannot activate. Filling them in this
// isolated test exercises the real strict schemas without supplying runtime IDs.
func TestPublishedDeploymentTemplatesRequireOwnerInputAndUseActualSchemas(t *testing.T) {
	directory := filepath.Join("..", "..", "..", "deployments", "compose", "enforcement-proxy-runtime")
	input, err := os.ReadFile(filepath.Join(directory, "identities.yaml.sample"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeIdentity(strings.NewReader(string(input))); err == nil {
		t.Fatal("unmodified identity template can activate")
	}
	filled := strings.NewReplacer("REPLACE_PROJECT", "project", "REPLACE_AGENT_SERVICE", "caller", "REPLACE_MCP_SERVICE", "tools").Replace(string(input))
	filled = strings.Replace(filled, `mas_id: ""`, `mas_id: test-mas`, 1)
	filled = strings.Replace(filled, `agent_id: ""`, `agent_id: test-caller`, 1)
	filled = strings.Replace(filled, `mcp_server_id: ""`, `mcp_server_id: test-mcp`, 1)
	filled = strings.Replace(filled, `agent_id: ""`, `agent_id: test-provider`, 1)
	ids, err := DecodeIdentity(strings.NewReader(filled))
	if err != nil {
		t.Fatal(err)
	}
	if len(ids.Workloads) != 2 || len(ids.ExternalDestinations) != 1 || ids.Workspace != "default" {
		t.Fatal("template omits canonical identity classes")
	}
	environment, err := os.ReadFile(filepath.Join(directory, "integration.env.sample"))
	if err != nil {
		t.Fatal(err)
	}
	values, err := parseLiteralDotenv(string(environment))
	if err != nil {
		t.Fatal(err)
	}
	if _, legacy := values["RUNTIME_SETUP"]; legacy {
		t.Fatal("published environment still requires an owner-authored setup descriptor")
	}
	if values["RUNTIME_ADAPTER"] != "envoy" && values["RUNTIME_ADAPTER"] != "shadi" {
		t.Fatal("published environment does not select an adapter")
	}
	for _, adapter := range []string{"envoy", "shadi"} {
		t.Run(adapter, func(t *testing.T) {
			path, env, manifest := deploymentContextFixture(t)
			entry := manifest["deployments"].([]any)[0].(map[string]any)
			entry["project"] = "project"
			saveDeploymentManifest(t, path, manifest)
			if err := os.WriteFile(env, append(append([]byte{}, environment...), []byte("\nRUNTIME_ADAPTER="+adapter+"\n")...), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry["identity_file"].(string), []byte(filled), 0600); err != nil {
				t.Fatal(err)
			}
			installations, err := LoadDockerInstallations(path)
			if err != nil || len(installations) != 1 {
				t.Fatalf("generated native enrollment schema: %v", err)
			}
			setup := installations[0]
			if setup.Adapter != adapter || setup.Bootstrap != "posix" || len(setup.Environment) != 0 {
				t.Fatal("public owner files did not compile into generated adapter setup")
			}
			file, err := os.Open(setup.IdentityFile)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			actual, err := DecodeIdentity(file)
			if err != nil || actual.MASID != ids.MASID || actual.Workloads[0].AgentID != ids.Workloads[0].AgentID {
				t.Fatal("canonical owner identities changed in enrollment")
			}
		})
	}
}
