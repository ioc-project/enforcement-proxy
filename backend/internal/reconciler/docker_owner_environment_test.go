// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func ownerRuntime(t *testing.T, contents string) (*DockerRuntime, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "installation.env")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	// Decode the internal path rather than storing the owner's values in a plan.
	raw, _ := json.Marshal(map[string]any{"owner_environment_file": path, "project": "sample", "project_directory": filepath.Dir(path), "gateway_service": "gateway", "adapter": "envoy", "files": []string{filepath.Join(filepath.Dir(path), "compose.yaml")}, "env_files": []string{path}})
	var setup DockerSetup
	if err := json.Unmarshal(raw, &setup); err != nil {
		t.Fatal(err)
	}
	return &DockerRuntime{Setup: setup}, path
}
func commandValues(values []string) map[string]string {
	result := map[string]string{}
	for _, value := range values {
		key, value, _ := strings.Cut(value, "=")
		result[key] = value
	}
	return result
}
func TestOwnerEnvironmentUpdatesReachEveryCommandAndModelFingerprint(t *testing.T) {
	t.Setenv("SIDECAR_IMAGE", "stale-shell:old")
	t.Setenv("CF_REGISTRY", "stale.registry/old")
	t.Setenv("ENFORCEMENT_SIDECAR_TAG", "stale")
	t.Setenv("CF_ENFORCEMENT_ADDRESS", "stale-cf:443")
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=pull\nCF_REGISTRY=first.registry/team/\nENFORCEMENT_SIDECAR_TAG=one\nCF_ENFORCEMENT_ADDRESS=first-cf:443\n")
	runtime.Setup.Environment = map[string]string{"SIDECAR_IMAGE": "stale-descriptor:old"}
	var last map[string]string
	runtime.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
		last = commandValues(command.Environment)
		return json.Marshal(ComposeModel{Name: "sample", Services: map[string]ComposeService{"gateway": {Image: last["SIDECAR_IMAGE"]}}})
	}
	_, first, err := runtime.Model(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if last["SIDECAR_IMAGE"] != "first.registry/team/ioc-scaling-enforcement-proxy-sidecar:one" || last["CF_ENFORCEMENT_ADDRESS"] != "first-cf:443" {
		t.Fatal("owner environment did not replace inherited selectors/runtime values")
	}
	if err := os.WriteFile(path, []byte("RUNTIME_IMAGES=pull\nCF_REGISTRY=second.registry/team\nENFORCEMENT_SIDECAR_TAG=two\nSIDECAR_IMAGE=explicit.registry/sidecar@sha256:opaque\nCF_ENFORCEMENT_ADDRESS=next-cf:443\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, second, err := runtime.Model(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first == second || last["SIDECAR_IMAGE"] != "explicit.registry/sidecar@sha256:opaque" || last["CF_ENFORCEMENT_ADDRESS"] != "next-cf:443" {
		t.Fatal("changed full reference/runtime values did not change current model")
	}
	if err := os.WriteFile(path, []byte("RUNTIME_IMAGES=pull\nCF_REGISTRY=second.registry/team\nENFORCEMENT_SIDECAR_TAG=three\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, third, err := runtime.Model(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if third == second || last["SIDECAR_IMAGE"] != "second.registry/team/ioc-scaling-enforcement-proxy-sidecar:three" {
		t.Fatal("removed explicit image retained an old derived/exported reference")
	}
}
func TestOwnerEnvironmentIsLiteralAndNeverExportsBuildToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "shell-build-token")
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=local\nCF_ENFORCEMENT_TLS_CA_FILE='/trust/next ca.crt'\nGITHUB_TOKEN=owner-private-build-token\n")
	sentinel := filepath.Join(filepath.Dir(path), "must-not-exist")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("PRIVATE_LITERAL='$(touch " + sentinel + ")'\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	runtime.Setup.Environment = map[string]string{"GITHUB_TOKEN": "internal-build-token"}
	raw, err := runtime.commandEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	values := commandValues(raw)
	if _, exists := values["GITHUB_TOKEN"]; exists {
		t.Fatal("build credential escaped into runtime Docker environment")
	}
	if values["CF_ENFORCEMENT_TLS_CA_FILE"] != "/trust/next ca.crt" || values["PRIVATE_LITERAL"] != "$(touch "+sentinel+")" {
		t.Fatal("owner values were expanded instead of read literally")
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("owner file executed as shell")
	}
}
func TestOwnerEnvironmentUnavailableOrInvalidFailsClosedWithoutValues(t *testing.T) {
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=local\n")
	calls := 0
	runtime.run = func(context.Context, dockerRuntimeCommand) ([]byte, error) { calls++; return nil, nil }
	for _, invalid := range []string{"RUNTIME_IMAGES=private-secret-invalid-mode\n", "RUNTIME_IMAGES=\"private-secret-unterminated\n"} {
		os.WriteFile(path, []byte(invalid), 0600)
		if _, err := runtime.execute(context.Background(), "read test model", dockerReadTimeout, "info"); err == nil || strings.Contains(err.Error(), "private-secret") {
			t.Fatal("invalid owner input was accepted or exposed")
		}
	}
	os.Remove(path)
	if _, err := runtime.execute(context.Background(), "read test model", dockerReadTimeout, "info"); err == nil {
		t.Fatal("missing owner file retained stale runtime environment")
	}
	if calls != 0 {
		t.Fatal("Docker called after owner input failed")
	}
}

func TestOwnerImagePolicyMatchesLauncherForEveryComponent(t *testing.T) {
	helper, err := filepath.Abs("../../../scripts/lib/enforcement-images.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, contents := range []string{
		"RUNTIME_IMAGES=local\n",
		"RUNTIME_IMAGES=local\nENFORCEMENT_SHADI_HOST_TAG=owner-one\nSIDECAR_IMAGE=private.registry/sidecar@sha256:opaque\n",
		"RUNTIME_IMAGES=pull\nCF_REGISTRY=private.registry/team/\nENFORCEMENT_SIDECAR_TAG=owner-two\nENFORCEMENT_OPERATOR_TAG=owner-three\nDEMO_SIDECAR_IMAGE=ignored-demo-compatibility:old\n",
	} {
		runtime, path := ownerRuntime(t, contents)
		environment, err := runtime.commandEnvironment()
		if err != nil {
			t.Fatal(err)
		}
		expected := commandValues(environment)
		script := `source "$1"
ENFORCEMENT_ENV_FILES=("$2")
ENFORCEMENT_LOCAL_ENV_FILES=("$2")
ENFORCEMENT_DISABLE_LEGACY_IMAGES=true
mode="$(enforcement_dotenv RUNTIME_IMAGES "$2")"
enforcement_resolve_images "${mode:-local}" || exit
OPERATOR_DOCKER_IMAGE="$(enforcement_image OPERATOR_DOCKER_IMAGE ENFORCEMENT_OPERATOR_TAG ioc-operator-docker ioc-scaling-enforcement-proxy-operator-docker)" || exit
for key in SIDECAR_IMAGE TRACEPARENT_WASM_IMAGE SHADI_VERIFIER_IMAGE SHADI_HOST_IMAGE SLIM_MCP_HOST_IMAGE OPERATOR_IMAGE OPERATOR_DOCKER_IMAGE MCP_GUARD_IMAGE OPENSHELL_MIDDLEWARE_IMAGE; do printf '%s=%s\n' "$key" "${!key}"; done`
		command := exec.Command("bash", "-c", script, "image-policy-parity", helper, path)
		command.Env = []string{"PATH=" + os.Getenv("PATH")}
		output, err := command.Output()
		if err != nil {
			t.Fatalf("launcher image policy failed: %v", err)
		}
		observed := commandValues(strings.Split(strings.TrimSpace(string(output)), "\n"))
		if len(observed) != len(ownerImagePolicy) {
			t.Fatal("launcher component policy coverage differs")
		}
		for _, policy := range ownerImagePolicy {
			if observed[policy.reference] != expected[policy.reference] {
				t.Fatalf("launcher/backend policy differ for %s", policy.reference)
			}
		}
	}
}
func TestDirectRuntimeAlsoExcludesBuildToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "inherited-build-token")
	runtime := DockerRuntime{Setup: DockerSetup{Environment: map[string]string{"GITHUB_TOKEN": "internal-build-token", "SIDECAR_IMAGE": "direct:unchanged"}}}
	raw, err := runtime.commandEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	values := commandValues(raw)
	if _, present := values["GITHUB_TOKEN"]; present {
		t.Fatal("direct runtime leaked build-only credential")
	}
	if values["SIDECAR_IMAGE"] != "direct:unchanged" {
		t.Fatal("direct internal image context unexpectedly changed")
	}
}

func TestOwnerEnvironmentCannotChangeTrustedDockerTransport(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix:///trusted-engine.sock")
	t.Setenv("DOCKER_CONTEXT", "trusted-context")
	pathBefore, homeBefore := os.Getenv("PATH"), os.Getenv("HOME")
	runtime, _ := ownerRuntime(t, "RUNTIME_IMAGES=local\nDOCKER_HOST=tcp://untrusted.invalid:2375\nDOCKER_CONTEXT=other\nDOCKER_CONFIG=/untrusted/config\nPATH=/untrusted/bin\nHOME=/untrusted/home\nCF_ENFORCEMENT_ADDRESS=owner-cf:443\n")
	raw, err := runtime.commandEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	values := commandValues(raw)
	if values["DOCKER_HOST"] != "unix:///trusted-engine.sock" || values["DOCKER_CONTEXT"] != "trusted-context" || values["PATH"] != pathBefore || values["HOME"] != homeBefore || values["DOCKER_CONFIG"] == "/untrusted/config" {
		t.Fatal("owner leaf changed trusted platform transport or executable lookup")
	}
	if values["CF_ENFORCEMENT_ADDRESS"] != "owner-cf:443" {
		t.Fatal("platform transport isolation suppressed legitimate CF update")
	}
}
func TestNativeRetirementDoesNotNeedOwnerEnvironmentAndStopsOnlyScopedMembers(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix:///trusted-engine.sock")
	runtime, path := ownerRuntime(t, "RUNTIME_IMAGES=invalid-secret\nDOCKER_HOST=tcp://untrusted.invalid:2375\n")
	os.RemoveAll(runtime.Setup.ProjectDirectory)
	_ = path
	owned, unrelated := strings.Repeat("a", 64), strings.Repeat("b", 64)
	calls := 0
	runtime.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
		calls++
		if info, err := os.Stat(command.Directory); err != nil || !info.IsDir() {
			t.Fatal("native retirement still depends on removed application cwd")
		}
		if commandValues(command.Environment)["DOCKER_HOST"] != "unix:///trusted-engine.sock" {
			t.Fatal("retirement switched Docker engine")
		}
		if len(command.Args) > 1 && command.Args[1] == "ls" {
			return []byte(`{"id":"` + owned + `","service":"caller","working_dir":"` + runtime.Setup.ProjectDirectory + `","oneoff":"false"}` + "\n" + `{"id":"` + unrelated + `","service":"unrelated","working_dir":"` + runtime.Setup.ProjectDirectory + `","oneoff":"false"}`), nil
		}
		if command.Args[len(command.Args)-1] != owned || strings.Contains(strings.Join(command.Args, " "), unrelated) {
			t.Fatal("retirement affected unselected member")
		}
		return nil, nil
	}
	if err := runtime.Stop(context.Background(), []string{"caller"}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal("retirement did not list and stop explicit scoped members")
	}
	if _, err := runtime.execute(context.Background(), "normal model observation", dockerReadTimeout, "info"); err == nil || calls != 2 {
		t.Fatal("normal qualification fell back after owner source disappeared")
	}
}

func TestOwnerImagePolicyHasNoMediationService(t *testing.T) {
	runtime, _ := ownerRuntime(t, "RUNTIME_IMAGES=local\n")
	environment, err := runtime.commandEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	for key := range commandValues(environment) {
		if key == "MEDIATION_CORE_IMAGE" || key == "ENFORCEMENT_PROXY_MEDIATION_TAG" {
			t.Fatalf("retired mediation service image selector generated: %s", key)
		}
	}
}
