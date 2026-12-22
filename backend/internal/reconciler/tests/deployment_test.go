// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	envinput "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/environment"
)

func TestDeploymentContextUsesNativeComposeOverridesAndDistinctStateForInstallationReplacement(t *testing.T) {
	path, env, _ := deploymentContextFixture(t)
	raw := "RUNTIME_ADAPTER=envoy\nCOMPOSE_PROJECT_NAME=new-project\nCOMPOSE_FILE=alternate.yaml:runtime.yaml\nCOMPOSE_ENV_FILES=one.env,two.env\nRUNTIME_INSTALLATION_ID=explicit-new\n"
	if err := os.WriteFile(env, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	configs, err := reconciler.LoadDockerInstallations(path)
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

func TestDeploymentContextCarriesTheCFTimeout(t *testing.T) {
	path, env, _ := deploymentContextFixture(t)
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\nCF_ENFORCEMENT_TIMEOUT=310s\n"), 0600); err != nil {
		t.Fatal(err)
	}
	configs, err := reconciler.LoadDockerInstallations(path)
	if err != nil {
		t.Fatal(err)
	}
	if c := configs[0]; c.CFTimeout != 310*time.Second {
		t.Fatalf("CF timeout was not carried: %+v", c)
	}
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\nCF_ENFORCEMENT_TIMEOUT=soon\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.LoadDockerInstallations(path); err == nil {
		t.Fatal("an invalid CF timeout must be refused")
	}
}

func TestDeploymentContextCannotRelocateStateOutsideSupervisorRoot(t *testing.T) {
	path, _, manifest := deploymentContextFixture(t)
	entry := manifest["deployments"].([]any)[0].(map[string]any)
	entry["output_directory"] = filepath.Join(t.TempDir(), "compose-stable")
	saveDeploymentManifest(t, path, manifest)
	if _, err := reconciler.LoadDockerInstallations(path); err == nil {
		t.Fatal("enrollment escaped its installation state root")
	}
}

func TestDeploymentContextDoesNotPersistCredentialsOrExposePartialEnvironment(t *testing.T) {
	path, env, manifest := deploymentContextFixture(t)
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\nAPI_KEY=super-private-enrollment-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	configs, err := reconciler.LoadDockerInstallations(path)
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
	if _, err := reconciler.LoadDockerInstallations(path); err == nil || strings.Contains(err.Error(), "super-private-enrollment-secret") {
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
	configs, err := reconciler.LoadDockerInstallations(path)
	if err != nil {
		t.Fatal(err)
	}
	if configs[0].Files[0] != filepath.Join(root, "apps", "travel", "compose.yaml") || configs[0].EnvFiles[0] != filepath.Join(root, "installation", "app.env") {
		t.Fatal("native invocation paths were double-prefixed")
	}
}

// The shipped templates intentionally cannot activate. Filling them in this
// isolated test exercises the real strict schemas without supplying runtime IDs.
func TestPublishedDeploymentTemplatesRequireOwnerInputAndUseActualSchemas(t *testing.T) {
	directory := filepath.Join("..", "..", "..", "..", "deployments", "compose", "enforcement-proxy-runtime")
	input, err := os.ReadFile(filepath.Join(directory, "identities.yaml.sample"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.DecodeIdentity(strings.NewReader(string(input))); err == nil {
		t.Fatal("unmodified identity template can activate")
	}
	filled := strings.NewReplacer("REPLACE_PROJECT", "project", "REPLACE_AGENT_SERVICE", "caller", "REPLACE_MCP_SERVICE", "tools").Replace(string(input))
	filled = strings.Replace(filled, `mas_id: ""`, `mas_id: test-mas`, 1)
	filled = strings.Replace(filled, `agent_id: ""`, `agent_id: test-caller`, 1)
	filled = strings.Replace(filled, `mcp_server_id: ""`, `mcp_server_id: test-mcp`, 1)
	filled = strings.Replace(filled, `agent_id: ""`, `agent_id: test-provider`, 1)
	ids, err := reconciler.DecodeIdentity(strings.NewReader(filled))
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
	values, err := envinput.Parse(string(environment))
	if err != nil {
		t.Fatal(err)
	}
	if _, legacy := values["RUNTIME_SETUP"]; legacy {
		t.Fatal("published environment still requires an owner-authored setup descriptor")
	}
	if values["RUNTIME_ADAPTER"] != "envoy" && values["RUNTIME_ADAPTER"] != "openshell" {
		t.Fatal("published environment does not select an adapter")
	}
	for _, adapter := range []string{"envoy", "openshell"} {
		t.Run(adapter, func(t *testing.T) {
			path, env, manifest := deploymentContextFixture(t)
			entry := manifest["deployments"].([]any)[0].(map[string]any)
			entry["project"] = "project"
			saveDeploymentManifest(t, path, manifest)
			settings := string(environment) + "\nRUNTIME_ADAPTER=" + adapter + "\n"
			if adapter == "openshell" {
				settings += openShellDeploymentEnvironment
			}
			if err := os.WriteFile(env, []byte(settings), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry["identity_file"].(string), []byte(filled), 0600); err != nil {
				t.Fatal(err)
			}
			installations, err := reconciler.LoadDockerInstallations(path)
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
			actual, err := reconciler.DecodeIdentity(file)
			if err != nil || actual.MASID != ids.MASID || actual.Workloads[0].AgentID != ids.Workloads[0].AgentID {
				t.Fatal("canonical owner identities changed in enrollment")
			}
		})
	}
}

func TestDockerManifestValidatesIsolationAndExplicitAdapters(t *testing.T) {
	_, _, opts := httpFixture(t)
	setup := reconciler.DockerSetup{Bootstrap: "posix", Version: 1, Adapter: "envoy", Installation: "one", Project: "one", ProjectDirectory: opts.OutputDirectory, Files: []string{filepath.Join(opts.OutputDirectory, "compose.yaml")}, IdentityFile: filepath.Join(opts.OutputDirectory, "ids.json"), OutputDirectory: filepath.Join(opts.OutputDirectory, "state-one"), GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444}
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
	configs, err := reconciler.LoadDockerInstallations(path)
	if err != nil || len(configs) != 1 || configs[0].Adapter != "envoy" || configs[0].Version != 1 {
		t.Fatalf("explicit setup: %v %#v", err, configs)
	}
	for _, missing := range []string{"version", "adapter"} {
		raw, _ := json.Marshal(setup)
		var fields map[string]any
		_ = json.Unmarshal(raw, &fields)
		delete(fields, missing)
		write(fields)
		if _, err = reconciler.LoadDockerInstallations(path); err == nil {
			t.Fatalf("missing explicit %s accepted", missing)
		}
	}
	second := setup
	second.Installation = "two"
	second.Adapter = "openshell"
	_, _, _, policy := openShellFixture(t)
	second.OpenShell = &policy
	second.Project = "two"
	second.OutputDirectory = filepath.Join(opts.OutputDirectory, "state-two")
	write(map[string]any{"version": 1, "installations": []reconciler.DockerSetup{setup, second}})
	if configs, err = reconciler.LoadDockerInstallations(path); err != nil || len(configs) != 2 {
		t.Fatalf("multi MAS: %v", err)
	}
	for _, change := range []string{"id", "project", "state", "nested", "adapter", "retired-adapter", "version"} {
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
			case "retired-adapter":
				bad.Adapter = "shadi"
				bad.OpenShell = nil
			case "version":
				bad.Version = 2
			}
			write(map[string]any{"version": 1, "installations": []reconciler.DockerSetup{setup, bad}})
			if _, err = reconciler.LoadDockerInstallations(path); err == nil {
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
		if _, err := reconciler.LoadDockerInstallations(path); err == nil {
			t.Fatalf("invalid manifest accepted: %s", raw)
		}
	}
}

func TestDeploymentContextReloadsLiteralOwnerEnvironment(t *testing.T) {
	path, env, _ := deploymentContextFixture(t)
	configs, state, err := reconciler.DockerSetupSnapshot(path)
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
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=openshell\nMAS_ID=unrelated-env-value\nRUNTIME_IDENTITY_FILE='identities.yaml'\n"+openShellDeploymentEnvironment), 0600); err != nil {
		t.Fatal(err)
	}
	configs, nextState, err := reconciler.DockerSetupSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	next := configs[0]
	if next.Adapter != "openshell" || next.GatewayService != "openshell-middleware" || next.ListenerPort != 15090 || next.Installation != first.Installation || next.OutputDirectory != first.OutputDirectory || nextState != state {
		t.Fatal("environment reload changed scope or did not switch adapter")
	}
	file, err := os.Open(next.IdentityFile)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ids, err := reconciler.DecodeIdentity(file)
	if err != nil || ids.MASID != "MAS/opaque:unchanged" || ids.Workloads[0].AgentID != "Agent/opaque:unchanged" {
		t.Fatalf("opaque owner IDs changed: %v", err)
	}
}

func TestDeploymentContextRejectsPartialOrUnknownInputsWithoutSecretDiagnostics(t *testing.T) {
	path, env, manifest := deploymentContextFixture(t)
	for _, raw := range []string{"RUNTIME_ADAPTER=\n", "RUNTIME_ADAPTER=shadi\n", "RUNTIME_ADAPTER='secret-not-an-adapter'\n", "RUNTIME_ADAPTER=\"unterminated-secret\n"} {
		if err := os.WriteFile(env, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := reconciler.DockerSetupSnapshot(path); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("invalid environment accepted or value exposed")
		}
	}
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest["unknown"] = true
	saveDeploymentManifest(t, path, manifest)
	if _, err := reconciler.LoadDockerInstallations(path); err == nil {
		t.Fatal("unknown manifest field accepted")
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"version":1,"state_directory":"/state","deployments":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.LoadDockerInstallations(path); err == nil {
		t.Fatal("duplicate manifest field accepted")
	}
}

func TestEmptyDeploymentEnrollmentIsAuthoritativeRemoval(t *testing.T) {
	path, _, manifest := deploymentContextFixture(t)
	manifest["deployments"] = []any{}
	saveDeploymentManifest(t, path, manifest)
	configs, state, err := reconciler.DockerSetupSnapshot(path)
	if err != nil || len(configs) != 0 || state != manifest["state_directory"] {
		t.Fatalf("explicit removal lost supervisor scope: %v", err)
	}
}

func TestDeploymentLeafFailureSuspendsOnlyItsWorkerAndPreservesRetirementInventory(t *testing.T) {
	path, firstEnv, manifest := deploymentContextFixture(t)
	root := filepath.Dir(firstEnv)
	first := manifest["deployments"].([]any)[0].(map[string]any)
	first["output_directory"] = filepath.Join(root, "state", "installations", "first-context", "compose-stable")
	second := map[string]any{}
	for key, value := range first {
		second[key] = value
	}
	second["project"] = "unrelated"
	second["installation"] = "second-installation"
	second["output_directory"] = filepath.Join(root, "state", "installations", "second-context", "second-installation")
	secondEnv := filepath.Join(root, "second.env")
	second["environment_file"] = secondEnv
	if err := os.WriteFile(secondEnv, []byte("RUNTIME_ADAPTER=envoy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest["deployments"] = []any{first, second}
	saveDeploymentManifest(t, path, manifest)
	if err := os.WriteFile(firstEnv, []byte("RUNTIME_ADAPTER=envoy\nRUNTIME_INSTALLATION_ID=first-owner-override\n"), 0600); err != nil {
		t.Fatal(err)
	}
	initial, err := reconciler.ObserveDockerSetup(path)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 4)
	stopped := make(chan string, 4)
	retired := []string{}
	progressRequests := make(chan struct{})
	progress := make(chan string, 1)
	supervisor := installationSupervisor{t: t, journalPath: filepath.Join(root, "retirement-journal.json"), run: func(ctx context.Context, c reconciler.DockerSetup, _ func(string, error)) error {
		started <- c.Installation
		if c.Installation == "second-installation" {
			for {
				select {
				case <-progressRequests:
					progress <- c.Installation
				case <-ctx.Done():
					stopped <- c.Installation
					return nil
				}
			}
		}
		<-ctx.Done()
		stopped <- c.Installation
		return nil
	}, retire: func(_ context.Context, c reconciler.DockerSetup) error {
		retired = append(retired, c.Installation)
		return nil
	}}
	defer supervisor.suspend()
	ctx := context.Background()
	if err := supervisor.update(ctx, initial.Configs); err != nil {
		t.Fatal(err)
	}
	for range initial.Configs {
		<-started
	}
	validDone := supervisor.workers["second-installation"].done
	for _, failure := range []string{"invalid", "missing"} {
		if failure == "invalid" {
			if err := os.WriteFile(firstEnv, []byte("RUNTIME_ADAPTER='incomplete\n"), 0600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(firstEnv); err != nil {
			t.Fatal(err)
		}
		partial, err := reconciler.ObserveDockerSetup(path)
		if err != nil {
			t.Fatalf("one unreadable leaf invalidated parent enrollment: %v", err)
		}
		if err := supervisor.updateObserved(ctx, partial); err != nil {
			t.Fatal(err)
		}
		if len(supervisor.workers) != 1 || supervisor.workers["second-installation"].done != validDone {
			t.Fatal("unrelated worker was stopped or restarted")
		}
		if _, known := supervisor.known["first-owner-override"]; !known || len(retired) != 0 {
			t.Fatal("unreadable leaf was inferred removed")
		}
		select {
		case progressRequests <- struct{}{}:
		case <-time.After(time.Second):
			t.Fatal("unrelated worker stopped making progress")
		}
		select {
		case id := <-progress:
			if id != "second-installation" {
				t.Fatal("wrong worker progressed")
			}
		case <-time.After(time.Second):
			t.Fatal("unrelated worker could not renew its work")
		}

	}
	select {
	case id := <-stopped:
		if id != "first-owner-override" {
			t.Fatal("unrelated worker stopped")
		}
	default:
		t.Fatal("broken leaf remained running")
	}
	restored := installationSupervisor{t: t, journalPath: supervisor.journalPath}
	if err := restored.restore(); err != nil {
		t.Fatal(err)
	}
	if len(restored.known) != 2 || len(restored.pendingRetirement) != 0 {
		t.Fatal("leaf failure changed durable retirement intent")
	}
	manifest["deployments"] = []any{second}
	saveDeploymentManifest(t, path, manifest)
	remaining, err := reconciler.ObserveDockerSetup(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := supervisor.updateObserved(ctx, remaining); err != nil {
		t.Fatal(err)
	}
	if len(retired) != 1 || retired[0] != "first-owner-override" {
		t.Fatal("explicit enrollment removal did not retire retained binding")
	}
}

func TestDeploymentObservationRejectsStructurallyInvalidParent(t *testing.T) {
	path, _, manifest := deploymentContextFixture(t)
	manifest["unknown"] = true
	saveDeploymentManifest(t, path, manifest)
	if _, err := reconciler.ObserveDockerSetup(path); err == nil {
		t.Fatal("invalid parent authority was treated as a leaf failure")
	}
}

const openShellDeploymentEnvironment = `OPENSHELL_GATEWAY=test
OPENSHELL_GATEWAY_ENDPOINT=https://host.docker.internal:18820
OPENSHELL_GATEWAY_ID=gateway
OPENSHELL_CLI_CONFIG_DIRECTORY=/trust/cli
OPENSHELL_GATEWAY_PUBLIC_KEY_FILE=/trust/public.pem
OPENSHELL_MIDDLEWARE_TLS_DIRECTORY=/trust/tls
`

func TestDeploymentCompilesCanonicalSourceProjectionAndOwnedReceipt(t *testing.T) {
	path, owner, _ := deploymentContextFixture(t)
	receipt := filepath.Join(filepath.Dir(owner), "provisioning-receipt.json")
	settings := fmt.Sprintf(`RUNTIME_ADAPTER=openshell
RUNTIME_IDENTITY_FILE=identities.yaml
RUNTIME_IDENTITY_RECEIPT=%s
RUNTIME_IDENTITY_PROJECTION='{"compose:travel/service:logical":"compose:travel/service:worker"}'
OPENSHELL_GATEWAY=test
OPENSHELL_GATEWAY_ENDPOINT=https://host.docker.internal:18820
OPENSHELL_GATEWAY_ID=gateway
OPENSHELL_CLI_CONFIG_DIRECTORY=/trust/cli
OPENSHELL_GATEWAY_PUBLIC_KEY_FILE=/trust/public.pem
OPENSHELL_MIDDLEWARE_TLS_DIRECTORY=/trust/tls
`, receipt)
	if err := os.WriteFile(owner, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	configs, _, err := reconciler.DockerSetupSnapshot(path)
	if err != nil || len(configs) != 1 {
		t.Fatalf("generated OpenShell context rejected: %v", err)
	}
	if configs[0].IdentityReceipt != receipt || configs[0].IdentityProjection["compose:travel/service:logical"] != "compose:travel/service:worker" || configs[0].IdentityFile != filepath.Join(filepath.Dir(owner), "identities.yaml") {
		t.Fatal("canonical source, projection or receipt lost in compilation")
	}
}

func TestOpenShellControllerWatchesCanonicalProjectionAndFencesPhysicalReplacement(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	mapping := map[string]string{}
	for index, item := range ids.Workloads {
		canonicalRef := item.Reference + "-canonical"
		mapping[canonicalRef] = item.Reference
		ids.Workloads[index].Reference = canonicalRef
	}
	callerRef := "compose:" + model.Name + "/service:browser"
	mapping[callerRef] = ""
	ids.Workloads = append(ids.Workloads, reconciler.WorkloadIdentity{Reference: callerRef, Kind: reconciler.AgentResource, AgentID: "external/browser"})
	config := reconciler.DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, IdentityFile: filepath.Join(t.TempDir(), "identities.yaml"), IdentityProjection: mapping, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}
	saveIdentity(t, config.IdentityFile, ids)
	f := &fakeDockerPlatform{model: model, digest: "model", physical: "native-uuid-generation-one"}
	c, err := openController(config, f)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	f.beforeApply = func() {
		if !readControl(t, c).Revoked {
			t.Fatal("mutation before revocation")
		}
	}
	ctx := context.Background()
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	first := readControl(t, c)
	if len(f.lastPlan.OpenShell.Sandboxes) != 3 {
		t.Fatal("browser caller received a sandbox")
	}
	for _, workload := range f.lastPlan.OpenShell.Sandboxes {
		if mapping[workload.WorkloadRef] != "compose:"+model.Name+"/service:"+workload.Service {
			t.Fatal("plan lost original canonical workload reference")
		}
	}
	ids.Workloads[len(ids.Workloads)-1].AgentID = "external/new-browser"
	saveIdentity(t, config.IdentityFile, ids)
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if second := readControl(t, c); second.Revoked || second.Generation == first.Generation {
		t.Fatal("ignored caller changed without revoking canonical revision")
	}
	ids.Workloads[0].AgentID = "external/new-member"
	saveIdentity(t, config.IdentityFile, ids)
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	f.physical = "native-uuid-generation-two"
	if c.Reconcile(ctx) == nil || !readControl(t, c).Revoked {
		t.Fatal("changed native UUID renewed old lease")
	}
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if readControl(t, c).Revoked {
		t.Fatal("fresh physical qualification did not recover")
	}
	if err := os.WriteFile(config.IdentityFile, []byte("mas_id: incomplete\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mutations := f.applies
	if c.Reconcile(ctx) == nil || !readControl(t, c).Revoked || f.applies != mutations {
		t.Fatal("invalid YAML mutated deployment or retained grant")
	}
}
