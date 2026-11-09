// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func deploymentContextFixture(t *testing.T) (string, string, map[string]any) {
	t.Helper()
	root := t.TempDir()
	env := filepath.Join(root, "integration.env")
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	entry := map[string]any{"version": 1, "installation": "compose-stable", "project": "travel", "project_directory": root, "files": []string{filepath.Join(root, "compose.yaml"), filepath.Join(root, "runtime.yaml")}, "env_files": []string{filepath.Join(root, ".env")}, "environment_file": env, "identity_file": filepath.Join(root, "identities.yaml"), "output_directory": filepath.Join(root, "state", "installations", "compose-stable")}
	manifest := map[string]any{"version": 1, "state_directory": filepath.Join(root, "state", "supervisor"), "deployments": []any{entry}}
	path := filepath.Join(root, "enrollment.json")
	saveDeploymentManifest(t, path, manifest)
	return path, env, manifest
}
func saveDeploymentManifest(t *testing.T, path string, manifest map[string]any) {
	t.Helper()
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}
func TestDeploymentContextReloadsLiteralOwnerEnvironment(t *testing.T) {
	path, env, _ := deploymentContextFixture(t)
	configs, state, err := dockerSetupSnapshot(path)
	if err != nil || len(configs) != 1 {
		t.Fatalf("compiled deployment: %v", err)
	}
	first := configs[0]
	if first.Bootstrap != "posix" || first.Adapter != "envoy" || first.GatewayService != "envoy" || first.ListenerPort != 8444 || first.StateDirectory != state {
		t.Fatal("Envoy defaults were not derived")
	}
	if len(first.Environment) != 0 || first.OwnerEnvironmentFile != env || first.EnvFiles[len(first.EnvFiles)-1] != env {
		t.Fatal("owner values persisted or installation file not last")
	}
	idsPath := filepath.Join(filepath.Dir(env), "identities.yaml")
	opaque := "workspace: default\nmas_id: MAS/opaque:unchanged\nworkloads:\n- workload_ref: compose:travel/service:agent\n  kind: agent\n  agent_id: Agent/opaque:unchanged\n"
	if err := os.WriteFile(idsPath, []byte(opaque), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=shadi\nMAS_ID=unrelated-env-value\nRUNTIME_IDENTITY_FILE='identities.yaml'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	configs, nextState, err := dockerSetupSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	next := configs[0]
	if next.Adapter != "shadi" || next.GatewayService != "agentbridge" || next.ListenerPort != 8443 || next.Installation != first.Installation || next.OutputDirectory != first.OutputDirectory || nextState != state {
		t.Fatal("environment reload changed scope or did not switch adapter")
	}
	file, err := os.Open(next.IdentityFile)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ids, err := DecodeIdentity(file)
	if err != nil || ids.MASID != "MAS/opaque:unchanged" || ids.Workloads[0].AgentID != "Agent/opaque:unchanged" {
		t.Fatalf("opaque owner IDs changed: %v", err)
	}
}
func TestDeploymentContextUsesNativeComposeOverridesAndDistinctStateForInstallationReplacement(t *testing.T) {
	path, env, _ := deploymentContextFixture(t)
	raw := "RUNTIME_ADAPTER=envoy\nCOMPOSE_PROJECT_NAME=new-project\nCOMPOSE_FILE=alternate.yaml:runtime.yaml\nCOMPOSE_ENV_FILES=one.env,two.env\nRUNTIME_INSTALLATION_ID=explicit-new\n"
	if err := os.WriteFile(env, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	configs, err := LoadDockerInstallations(path)
	if err != nil {
		t.Fatal(err)
	}
	c := configs[0]
	root := filepath.Dir(env)
	if c.Project != "new-project" || len(c.Files) != 2 || c.Files[0] != filepath.Join(root, "alternate.yaml") || c.Files[1] != filepath.Join(root, "runtime.yaml") {
		t.Fatalf("native Compose file selection was not retained: %+v", c.Files)
	}
	if len(c.EnvFiles) != 3 || c.EnvFiles[0] != filepath.Join(root, "one.env") || c.EnvFiles[1] != filepath.Join(root, "two.env") || c.EnvFiles[2] != env {
		t.Fatal("native environment precedence changed")
	}
	if c.Installation != "explicit-new" || filepath.Base(c.OutputDirectory) != "explicit-new" {
		t.Fatal("replacement installation reused incompatible durable state")
	}
}
func TestDeploymentContextRejectsPartialOrUnknownInputsWithoutSecretDiagnostics(t *testing.T) {
	path, env, manifest := deploymentContextFixture(t)
	for _, raw := range []string{"RUNTIME_ADAPTER=\n", "RUNTIME_ADAPTER='secret-not-an-adapter'\n", "RUNTIME_ADAPTER=\"unterminated-secret\n"} {
		if err := os.WriteFile(env, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := dockerSetupSnapshot(path); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("invalid environment accepted or value exposed")
		}
	}
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest["unknown"] = true
	saveDeploymentManifest(t, path, manifest)
	if _, err := LoadDockerInstallations(path); err == nil {
		t.Fatal("unknown manifest field accepted")
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"version":1,"state_directory":"/state","deployments":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDockerInstallations(path); err == nil {
		t.Fatal("duplicate manifest field accepted")
	}
}
func TestEmptyDeploymentEnrollmentIsAuthoritativeRemoval(t *testing.T) {
	path, _, manifest := deploymentContextFixture(t)
	manifest["deployments"] = []any{}
	saveDeploymentManifest(t, path, manifest)
	configs, state, err := dockerSetupSnapshot(path)
	if err != nil || len(configs) != 0 || state != manifest["state_directory"] {
		t.Fatalf("explicit removal lost supervisor scope: %v", err)
	}
}

func TestDeploymentContextCannotRelocateStateOutsideSupervisorRoot(t *testing.T) {
	path, _, manifest := deploymentContextFixture(t)
	entry := manifest["deployments"].([]any)[0].(map[string]any)
	entry["output_directory"] = filepath.Join(t.TempDir(), "compose-stable")
	saveDeploymentManifest(t, path, manifest)
	if _, err := LoadDockerInstallations(path); err == nil {
		t.Fatal("enrollment escaped its installation state root")
	}
}
