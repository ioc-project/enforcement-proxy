// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLiteralDotenvMatchesOwnerFileQuotingWithoutExecution(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "must-not-exist")
	raw := "export RUNTIME_ADAPTER : envoy # inline\nAPI_KEY='private # literal'\nEMPTY= # comment\nHASH=literal#hash\nDOUBLE=\"line\\nnext\\t\\\"quote\\\\end\" # trailing\nSINGLE='don\\'t \\\\ expand'\nMULTI=\"first\nsecond\"\nREPEATED=first\nREPEATED=second\nLITERAL=$(touch " + marker + ") ${HOME} `id`\ninvalid assignment ignored\n"
	got, err := parseLiteralDotenv(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"RUNTIME_ADAPTER": "envoy", "API_KEY": "private # literal", "EMPTY": "", "HASH": "literal#hash", "DOUBLE": "line\nnext\t\"quote\\end", "SINGLE": "don't \\\\ expand", "MULTI": "first\nsecond", "REPEATED": "second", "LITERAL": "$(touch " + marker + ") ${HOME} `id`"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("literal dotenv mismatch: keys=%v", materialSortedNames(got))
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("dotenv data was executed")
	}
	for _, raw := range []string{"KEY='unterminated", "KEY=\"value\" unexpected", "KEY='trailing newline\n"} {
		if _, err := parseLiteralDotenv(raw); err == nil {
			t.Fatal("incomplete quoted input accepted")
		}
	}
}
func TestDeploymentContextDoesNotPersistCredentialsOrExposePartialEnvironment(t *testing.T) {
	path, env, manifest := deploymentContextFixture(t)
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\nAPI_KEY=super-private-enrollment-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	configs, err := LoadDockerInstallations(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(configs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "super-private-enrollment-secret") {
		t.Fatal("installation credentials persisted in supervisor configuration")
	}
	entry := manifest["deployments"].([]any)[0].(map[string]any)
	entry["unknown"] = "super-private-enrollment-secret"
	saveDeploymentManifest(t, path, manifest)
	if _, err := LoadDockerInstallations(path); err == nil || strings.Contains(err.Error(), "super-private-enrollment-secret") {
		t.Fatal("invalid enrollment accepted or data leaked")
	}
}
func TestDeploymentContextResolvesNativeOverridesFromCapturedInvocation(t *testing.T) {
	path, env, manifest := deploymentContextFixture(t)
	root := filepath.Dir(env)
	entry := manifest["deployments"].([]any)[0].(map[string]any)
	entry["project_directory"] = filepath.Join(root, "apps", "travel")
	entry["invocation_directory"] = root
	entry["files"] = []string{filepath.Join(root, "apps", "travel", "compose.yaml"), filepath.Join(root, "runtime.yaml")}
	saveDeploymentManifest(t, path, manifest)
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\nCOMPOSE_FILE=apps/travel/compose.yaml\nCOMPOSE_ENV_FILES=installation/app.env\n"), 0600); err != nil {
		t.Fatal(err)
	}
	configs, err := LoadDockerInstallations(path)
	if err != nil {
		t.Fatal(err)
	}
	if configs[0].Files[0] != filepath.Join(root, "apps", "travel", "compose.yaml") || configs[0].EnvFiles[0] != filepath.Join(root, "installation", "app.env") {
		t.Fatal("native invocation paths were double-prefixed")
	}
}
