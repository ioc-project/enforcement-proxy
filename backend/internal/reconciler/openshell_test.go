// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/openshellmiddleware"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func openShellFixture(t *testing.T) (IdentityConfig, ComposeModel, EnvoyOptions, OpenShellOptions) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	for name, service := range model.Services {
		service.Image, service.ImageID = "fixture:local", "sha256:"+strings.Repeat("a", 64)
		service.NetworkMode = ""
		service.Entrypoint = []string{"/usr/local/bin/python3"}
		service.Command = []string{"app.py"}
		service.Healthcheck = &ComposeHealthcheck{Test: []string{"CMD", "/bin/sh", "-c", "exit 0"}}
		model.Services[name] = service
	}
	model.Services[openShellClient] = model.Services["gateway"]
	policy := OpenShellOptions{Gateway: "test", Endpoint: "https://host.docker.internal:18820", GatewayID: "gateway-actual", Audience: "urn:ioc:openshell:mediation", Middleware: "ioc-mediation", ConfigDirectory: "/trust/cli", PublicKeyFile: "/trust/gateway-public.pem", TLSDirectory: "/trust/middleware"}
	return ids, model, opts, policy
}

func TestOpenShellPlanCanonicalReplicasAndExactRoutes(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	first, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.OpenShell.Sandboxes) != 3 || len(first.OpenShell.Tunnels) != 2 {
		t.Fatal("missing physical sandboxes/tunnels")
	}
	for _, w := range first.OpenShell.Sandboxes {
		if w.Image != model.Services[w.Service].ImageID || w.Environment["MAS_ID"] != ids.MASID || !strings.HasPrefix(w.AgentID, "canonical-") {
			t.Fatal("inferred identity or unpinned image")
		}
		for _, route := range w.Routes {
			if !strings.HasPrefix(route.DestinationAgentID, "canonical-") {
				t.Fatal("unbound HTTP destination")
			}
			if route.Method != "POST" && !(route.Protocol == "mcp" && route.Control && (route.Method == "GET" || route.Method == "DELETE") && len(route.JSONRPCMethods) == 0) {
				t.Fatal("non-message HTTP route is not exact MCP stream/session control")
			}
			if route.Protocol == "mcp" && !route.Control && !slices.Equal(route.JSONRPCMethods, []string{"tools/call"}) {
				t.Fatal("ungoverned tool call")
			}
		}
	}
	n := 2
	s := model.Services["worker"]
	s.Scale = &n
	model.Services["worker"] = s
	scaled, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(scaled.OpenShell.Sandboxes) != 4 || scaled.Generation == first.Generation || scaled.InputFingerprint == first.InputFingerprint {
		t.Fatal("scale did not replace physical generation")
	}
	if scaled.OpenShell.Sandboxes["worker-0"].AgentID != scaled.OpenShell.Sandboxes["worker-1"].AgentID || scaled.OpenShell.Sandboxes["worker-0"].Name == scaled.OpenShell.Sandboxes["worker-1"].Name {
		t.Fatal("replicas lost shared canonical identity or unique physical name")
	}
	otherEpoch := opts
	otherEpoch.Epoch = "new-writer"
	restarted, err := BuildOpenShellPlan(ids, model, otherEpoch, policy)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.InputFingerprint != scaled.InputFingerprint || restarted.Generation == scaled.Generation {
		t.Fatal("epoch incorrectly became logical input or reused generation")
	}
	for _, w := range restarted.OpenShell.Sandboxes {
		if openShellUUID.MatchString(w.Name) {
			t.Fatal("planned name masquerades as authenticated UUID")
		}
	}
}

func TestOpenShellClientDoesNotDuplicateBaseSecurityLists(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	base := model.Services[openShellClient]
	base.SecurityOpt = []string{"no-new-privileges:true"}
	base.CapDrop = []string{"ALL"}
	base.Tmpfs = []string{"/tmp:rw,noexec,nosuid,size=32m,mode=1777"}
	model.Services[openShellClient] = base
	plan, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	var override map[string]map[string]map[string]any
	if err := json.Unmarshal(plan.ComposeOverride, &override); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"security_opt", "cap_drop", "tmpfs"} {
		if _, exists := override["services"][openShellClient][key]; exists {
			t.Fatal("Compose merge duplicates base security list", key)
		}
	}
}

func TestOpenShellAliasesShareAuthorizationRoutesButKeepApplicationNames(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	model.Services["coordinator"].Environment["A2A_HTTP_URLS"] = `{"primary":"http://worker:8000","secondary":"http://worker:8000","other-path":"http://worker:8000/other"}`
	plan, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	w := plan.OpenShell.Sandboxes["coordinator-0"]
	var aliases map[string]string
	if err := json.Unmarshal([]byte(w.Environment["A2A_HTTP_URLS"]), &aliases); err != nil {
		t.Fatal(err)
	}
	if len(aliases) != 3 || aliases["primary"] != aliases["secondary"] || aliases["other-path"] == aliases["primary"] {
		t.Fatal("application aliases were removed or distinct paths collapsed", aliases)
	}
	var paths []string
	for _, route := range w.Routes {
		if route.Protocol == "a2a" {
			paths = append(paths, route.Path)
		}
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"/message:send", "/message:stream", "/other/message:send", "/other/message:stream"}) {
		t.Fatal("identical routes duplicated or distinct routes lost", paths)
	}
	config := openshellmiddleware.Config{GatewayID: policy.GatewayID, Audience: policy.Audience, PublicKeyFile: policy.PublicKeyFile,
		Activation: &runtimegate.Reference{}, Sandboxes: []openshellmiddleware.Sandbox{{ID: "sandbox", MASID: ids.MASID, AgentID: w.AgentID, Routes: w.Routes}}}
	if err := config.Validate(); err != nil {
		t.Fatalf("planned aliases fail middleware validation: %v", err)
	}
	repeated, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil || repeated.Generation != plan.Generation || !reflect.DeepEqual(repeated.OpenShell.Sandboxes["coordinator-0"].Routes, w.Routes) {
		t.Fatal("alias routing is not deterministic", err)
	}
}

func TestOpenShellPhysicalNamesFitPinnedGatewayContract(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	n := 2
	worker := model.Services["worker"]
	worker.Scale = &n
	model.Services["worker"] = worker
	first, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	opts.Epoch = "replacement-writer"
	replacement, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	validName := regexp.MustCompile(`^ioc-[0-9a-f]{15}$`)
	seen := map[string]bool{}
	for key, sandbox := range first.OpenShell.Sandboxes {
		if len(sandbox.Name) > 19 || !validName.MatchString(sandbox.Name) || seen[sandbox.Name] {
			t.Fatalf("sandbox name violates pinned routable-name contract: %q", sandbox.Name)
		}
		seen[sandbox.Name] = true
		if repeated.OpenShell.Sandboxes[key].Name != sandbox.Name || replacement.OpenShell.Sandboxes[key].Name == sandbox.Name {
			t.Fatal("physical names must be stable within a generation and change on replacement")
		}
		if replacement.OpenShell.Sandboxes[key].AgentID != sandbox.AgentID {
			t.Fatal("physical name replacement changed canonical identity")
		}
	}
}

func TestOpenShellOTLPBaseIncludesAllNativeSignals(t *testing.T) {
	for _, setting := range []string{"OTLP_HTTP_ENDPOINT", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		for _, prefix := range []string{"", "/collector"} {
			t.Run(setting+prefix, func(t *testing.T) {
				ids, model, opts, policy := openShellFixture(t)
				worker := model.Services["worker"]
				worker.Environment[setting] = "https://telemetry.example:4318" + prefix
				model.Services["worker"] = worker
				plan, err := BuildOpenShellPlan(ids, model, opts, policy)
				if err != nil {
					t.Fatal(err)
				}
				telemetry := plan.OpenShell.Sandboxes["worker-0"].Telemetry
				paths := []string{}
				for _, route := range telemetry {
					if route.Host != "telemetry.example" || route.Port != 4318 || route.Method != "POST" || route.Scheme != "https" {
						t.Fatal("telemetry escaped the configured receiver", route)
					}
					paths = append(paths, route.Path)
				}
				if !slices.Equal(paths, []string{prefix + "/v1/traces", prefix + "/v1/logs", prefix + "/v1/metrics"}) {
					t.Fatal("native OTLP signals were omitted", paths)
				}
			})
		}
	}
}

func TestOpenShellRejectsUnsupportedComposeAndMissingDestinations(t *testing.T) {
	for _, change := range []func(*IdentityConfig, *ComposeModel){
		func(_ *IdentityConfig, m *ComposeModel) {
			s := m.Services["worker"]
			s.Unsupported = []string{"privileged"}
			m.Services["worker"] = s
		},
		func(_ *IdentityConfig, m *ComposeModel) {
			s := m.Services["worker"]
			s.Volumes = []VolumeMount{{"bind", "/data", "/data", false}}
			m.Services["worker"] = s
		},
		func(_ *IdentityConfig, m *ComposeModel) {
			s := m.Services["worker"]
			s.Healthcheck.Disable = true
			m.Services["worker"] = s
		},
		func(_ *IdentityConfig, m *ComposeModel) {
			m.Services["worker"].Healthcheck.Test = []string{"CMD-SHELL", "exit 0"}
		},
		func(_ *IdentityConfig, m *ComposeModel) {
			s := m.Services["worker"]
			n := 0
			s.Scale = &n
			m.Services["worker"] = s
		},
		func(i *IdentityConfig, _ *ComposeModel) { i.ExternalDestinations = nil },
		func(_ *IdentityConfig, m *ComposeModel) {
			m.Services["worker"].Environment["MCP_SERVER_URL"] = "http://unknown:8001/mcp"
		},
		func(_ *IdentityConfig, m *ComposeModel) {
			m.Services["worker"].Environment["OTLP_HTTP_ENDPOINT"] = "https://provider.example/v1/traces"
		},
	} {
		ids, model, opts, policy := openShellFixture(t)
		change(&ids, &model)
		if _, err := BuildOpenShellPlan(ids, model, opts, policy); err == nil {
			t.Fatal("unsupported or ambiguous input accepted")
		}
	}
	var service ComposeService
	if err := json.Unmarshal([]byte(`{"image":"app","privileged":true,"deploy":{"resources":{"limits":{"memory":"1G"}}}}`), &service); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(service.Unsupported, "privileged") || !slices.Contains(service.Unsupported, "deploy.resources") {
		t.Fatal("unknown Compose semantics silently discarded")
	}
}

func TestOpenShellPolicyInspectedRequiredAndTelemetrySeparate(t *testing.T) {
	routes := []openshellmiddleware.Route{{Scheme: "https", Host: "business.example", Port: 443, Method: "POST", Path: "/v1/chat/completions"}}
	telemetry := []openshellmiddleware.Route{{Scheme: "http", Host: "telemetry.example", Port: 4318, Method: "POST", Path: "/v1/traces"}}
	policy := openShellPolicy(routes, telemetry, "ioc-mediation")
	stage := policy["network_middlewares"].(map[string]any)["ioc"].(map[string]any)
	if stage["name"] != "ioc" || stage["middleware"] != "ioc-mediation" || stage["on_error"] != "fail_closed" || !reflect.DeepEqual(stage["endpoints"].(map[string]any)["include"], []string{"business.example"}) {
		t.Fatal("middleware optional or telemetry selector shares business")
	}
	for key, p := range policy["network_policies"].(map[string]any) {
		if p.(map[string]any)["name"] != key {
			t.Fatal("generated policy omits canonical name")
		}
		for _, endpoint := range p.(map[string]any)["endpoints"].([]any) {
			if e := endpoint.(map[string]any); e["protocol"] != "rest" || e["enforcement"] != "enforce" {
				t.Fatal("opaque network grant")
			}
			if _, present := endpoint.(map[string]any)["tls"]; present {
				t.Fatal("authored policy must omit TLS mode to retain pinned automatic termination")
			}
		}
	}
	raw, _ := json.Marshal(policy)
	if !openShellPolicyMatches(raw, openShellCanonicalPolicyFixture(t, raw)) {
		t.Fatal("generated policy rejects pinned canonical response")
	}
	policy["network_policies"].(map[string]any)["bypass"] = map[string]any{"endpoints": []any{}}
	changed, _ := json.Marshal(policy)
	if openShellPolicyMatches(raw, changed) {
		t.Fatal("additional network grant accepted")
	}
}

// Pinned get serializes names derived from map keys and omits empty config.
func openShellCanonicalPolicyFixture(t *testing.T, raw []byte) []byte {
	t.Helper()
	var policy map[string]any
	if err := json.Unmarshal(raw, &policy); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"network_policies", "network_middlewares"} {
		entries, _ := policy[field].(map[string]any)
		for key, value := range entries {
			entry := value.(map[string]any)
			if entry["name"] == nil || entry["name"] == "" {
				entry["name"] = key
			}
			if config, ok := entry["config"].(map[string]any); ok && len(config) == 0 {
				delete(entry, "config")
			}
		}
	}
	canonical, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func TestOpenShellImmutableMaterialAndSharedControllerLifecycle(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	path := filepath.Join(t.TempDir(), "identities.json")
	saveIdentity(t, path, ids)
	setup := DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/deployment/compose.yaml"}, IdentityFile: path, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}
	fake := &fakeDockerPlatform{model: model, digest: "model", physical: "sandbox-instance-one"}
	c, err := openDockerController(setup, fake)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fake.beforeApply = func() {
		if !readControl(t, c).Revoked {
			t.Fatal("applied before common lease revocation")
		}
	}
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := readControl(t, c)
	fake.physical = "sandbox-restarted"
	if c.Reconcile(context.Background()) == nil || !readControl(t, c).Revoked {
		t.Fatal("restarted sandbox renewed old generation")
	}
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if first.Generation == readControl(t, c).Generation {
		t.Fatal("restart reused activation generation")
	}
	if fake.applies != 2 {
		t.Fatal("replacement not applied")
	}
	n := 2
	service := fake.model.Services["worker"]
	service.Scale = &n
	fake.model.Services["worker"] = service
	fake.digest = "scaled"
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fake.applies != 3 {
		t.Fatal("scaling did not reconcile")
	}
	prior := readControl(t, c)
	c.Close()
	reopened, err := openDockerController(setup, fake)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	c = reopened
	if !readControl(t, c).Revoked {
		t.Fatal("writer restart did not revoke")
	}
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if readControl(t, c).Generation == prior.Generation || fake.applies != 4 {
		t.Fatal("writer restart reused prior generation")
	}
	ids.Workloads = []WorkloadIdentity{}
	saveIdentity(t, path, ids)
	if err := c.Reconcile(context.Background()); err != nil || c.state.Phase != "Retired" || !readControl(t, c).Revoked {
		t.Fatal("removal did not retire common lease", err)
	}
	plan, err := BuildOpenShellPlan(func() IdentityConfig { i, _, _, _ := openShellFixture(t); return i }(), model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	material, err := MaterializeOpenShellPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(material.OverridePath, []byte(`{"services":{}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := MaterializeOpenShellPlan(plan, opts); err == nil {
		t.Fatal("mutated generation accepted")
	}
}

func TestOpenShellApplierUsesActualUUIDAndNoUnconfinedOriginal(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	worker := model.Services["worker"]
	worker.DependsOn = map[string]ComposeDependency{"coordinator": {Condition: "service_healthy"}}
	model.Services["worker"] = worker
	model.Services["coordinator"].Environment["PRIVATE_APP_TOKEN"] = "never-persist-this"
	model.Services["coordinator"].Environment["PATH"] = "/app/bin"
	model.Services["coordinator"].Environment["XDG_CONFIG_HOME"] = "/app/config"
	model.Services["coordinator"].Environment["OPENSHELL_GATEWAY_INSECURE"] = "true"
	model.Services["coordinator"].Environment["COMPOSE_PORT"] = "8081"
	model.Services["coordinator"].Healthcheck.Test = []string{"CMD", "/bin/sh", "-c", `test "$IMAGE_PORT" = 8080 && test "$IMAGE_LITERAL" = 'literal$$image=value' && test "$COMPOSE_PORT" = 8081`}
	plan, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	material, err := MaterializeOpenShellPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	d := &DockerRuntime{Setup: DockerSetup{Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, OpenShell: &policy}}
	clientID := strings.Repeat("b", 64)
	originalID := strings.Repeat("c", 64)
	created := map[string]openShellStatus{}
	physicalContainers := map[string]string{}
	clientRunning := false
	clientStarts := 0
	createdCount := 0
	stoppedUnrelated := false
	removed := false
	seenCreate := false
	probed := map[string]bool{}
	probeEnvironments := map[string][]string{}
	d.run = func(_ context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
		a := cmd.Args
		joined := strings.Join(a, " ")
		encode := func(v any) ([]byte, error) { raw, err := json.Marshal(v); return raw, err }
		if a[0] == "info" {
			return []byte("Linux"), nil
		}
		if a[0] == "image" && slices.Contains(a, "{{json .Config.Env}}") {
			if a[len(a)-1] != model.Services["worker"].ImageID {
				t.Fatal("image environment not read from pinned image")
			}
			return encode([]string{"IMAGE_PORT=8080", "IMAGE_LITERAL=literal$$image=value", "COMPOSE_PORT=9090", "IMAGE_PRIVATE=never-persist-image-secret"})
		}
		if a[0] == "compose" {
			if slices.Contains(a, "config") {
				return encode(model)
			}
			if slices.Contains(a, "ps") {
				return []byte(clientID), nil
			}
			if slices.Contains(a, "up") && a[len(a)-1] == openShellClient {
				clientStarts++
				if clientStarts > 1 {
					clientID = strings.Repeat("e", 64)
				}
				clientRunning = true
			}
			return nil, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "ls" {
			if slices.Contains(a, "id="+clientID) {
				return []byte(clientID), nil
			}
			for _, arg := range a {
				if strings.HasPrefix(arg, "label=openshell.ai/sandbox-id=") {
					uuid := strings.TrimPrefix(arg, "label=openshell.ai/sandbox-id=")
					id := materialDigest([]byte(uuid))
					physicalContainers[id] = uuid
					return []byte(id), nil
				}
			}
			if slices.Contains(a, "{{.ID}}") {
				if strings.Contains(joined, "service=worker") && !removed {
					return []byte(originalID), nil
				}
				return nil, nil
			}
			if removed {
				var rows []string
				for _, item := range []struct{ id, service string }{{clientID, openShellClient}, {strings.Repeat("f", 64), d.Setup.GatewayService}, {strings.Repeat("9", 64), "unrelated-service"}} {
					row, _ := json.Marshal(map[string]string{"id": item.id, "service": item.service, "working_dir": d.Setup.ProjectDirectory, "oneoff": "false"})
					rows = append(rows, string(row))
				}
				return []byte(strings.Join(rows, "\n")), nil
			}
			return encode(map[string]any{"id": originalID, "service": "worker", "working_dir": d.Setup.ProjectDirectory, "oneoff": "false"})
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "rm" {
			removed = true
			return nil, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "stop" {
			if slices.Contains(a, clientID) {
				clientRunning = false
			}
			if slices.Contains(a, strings.Repeat("9", 64)) {
				stoppedUnrelated = true
			}
			return nil, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "inspect" {
			id := a[len(a)-1]
			if id == originalID {
				return encode(map[string]any{"project": d.Setup.Project, "service": "worker", "directory": d.Setup.ProjectDirectory, "oneoff": "false", "running": false})
			}
			if uuid, ok := physicalContainers[id]; ok {
				return encode(map[string]any{"id": id, "image": model.Services["worker"].ImageID, "running": true, "network": "none", "privileged": false, "pid": "", "sandbox": uuid, "started": "2026-11-03T00:00:00Z", "restarts": 0, "mounts": []any{}})
			}
			return encode(map[string]any{"id": clientID, "project": d.Setup.Project, "service": openShellClient, "directory": d.Setup.ProjectDirectory, "running": clientRunning, "ip": "172.17.0.20"})
		}
		if a[0] == "exec" && slices.Contains(a, "--version") {
			return []byte("openshell 0.1.6\n"), nil
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox create") {
			if !removed {
				t.Fatal("created sandbox before removing unconfined original")
			}
			seenCreate = true
			envPath := a[slices.Index(a, "--env-file")+1]
			envRaw, err := os.ReadFile(envPath)
			if err != nil {
				t.Fatal(err)
			}
			aliases := map[string]string{}
			for _, line := range strings.Split(strings.TrimSpace(string(envRaw)), "\n") {
				if !strings.HasPrefix(line, "IOC_OPENSHELL_APP_ENV_") {
					t.Fatal("application variable entered CLI environment", line)
				}
				key, value, _ := strings.Cut(line, "=")
				aliases[key] = value
			}
			name := a[slices.Index(a, "--name")+1]
			probeEnvironments[name] = nil
			for i, arg := range a {
				if arg == "--env-from" {
					key, alias, ok := strings.Cut(a[i+1], "=")
					if !ok || !strings.HasPrefix(alias, "IOC_OPENSHELL_APP_ENV_") {
						t.Fatal("sandbox binding lost CLI isolation")
					}
					probeEnvironments[name] = append(probeEnvironments[name], key+"="+aliases[alias])
				}
			}
			var service string
			for _, w := range plan.OpenShell.Sandboxes {
				if w.Name == name {
					service = w.Service
				}
			}
			createdCount++
			status := openShellStatus{ID: fmt.Sprintf("11111111-2222-4333-8444-%012d", createdCount), Name: name, Workspace: "default", Labels: map[string]string{openShellOwnerLabel: d.openShellOwner(), openShellGenerationLabel: plan.Generation, openShellServiceLabel: service}}
			created[name] = status
			return encode(status)
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox get") {
			name := a[slices.Index(a, "get")+1]
			status := created[name]
			for key, w := range plan.OpenShell.Sandboxes {
				if w.Name == name {
					raw, err := os.ReadFile(filepath.Join(opts.OutputDirectory, "openshell", plan.Generation, key+".json"))
					if err != nil {
						return nil, err
					}
					status.Policy = openShellCanonicalPolicyFixture(t, raw)
				}
			}
			status.PolicySource, status.Admission.State, status.Revision, status.Admission.PolicyVersion = "sandbox", "accepted", 2, 2
			return encode(status)
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox list") {
			if !clientRunning {
				t.Fatal("retirement used stopped client")
			}
			items := []openShellStatus{}
			for _, item := range created {
				items = append(items, item)
			}
			return encode(map[string]any{"sandboxes": items, "next_page_token": ""})
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox delete") {
			delete(created, a[slices.Index(a, "delete")+1])
			return nil, nil
		}
		if a[0] == "exec" && slices.Contains(a, "ioc-release") {
			name := a[slices.Index(a, "sandbox")+2]
			for _, w := range plan.OpenShell.Sandboxes {
				if w.Name != name {
					continue
				}
				for _, other := range plan.OpenShell.Sandboxes {
					if slices.Contains(w.Dependencies, other.Service) && !probed[other.Name] {
						t.Fatal("released dependent before dependency readiness")
					}
				}
			}
			return nil, nil
		}
		if a[0] == "exec" && strings.Contains(joined, "sandbox exec") {
			name := a[slices.Index(a, "sandbox")+2]
			argv := a[slices.Index(a, "--")+1:]
			probe := exec.Command(argv[0], argv[1:]...)
			// Match OpenShell exec: no inherited image/process environment.
			probe.Env = probeEnvironments[name]
			output, err := probe.CombinedOutput()
			if err != nil {
				t.Fatalf("readiness without inherited image ENV failed: %v", err)
			}
			probed[name] = true
			return output, nil
		}
		if a[0] == "exec" {
			return nil, nil
		}
		return nil, errors.New("unexpected fixture command")
	}
	if err := d.ApplyOpenShell(context.Background(), plan, material.OverridePath, nil); err != nil {
		t.Fatal(err)
	}
	if !removed || !seenCreate {
		t.Fatal("missing real sandbox creation/removal path")
	}
	r, err := d.readOpenShellReceipt()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(opts.OutputDirectory, "openshell", plan.Generation, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	config, err := openshellmiddleware.ReadConfig(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if config.Activation == nil || config.Activation.Generation != plan.Generation || config.GatewayID != policy.GatewayID || len(config.Sandboxes) != 3 {
		t.Fatal("incomplete actual mapping")
	}
	for _, bound := range config.Sandboxes {
		found := false
		for _, actual := range r.Sandboxes {
			if actual.ID == bound.ID {
				if bound.WorkloadRef != actual.WorkloadRef {
					t.Fatal("middleware mapping lost canonical workload reference")
				}
				if actual.WorkloadRef != "compose:"+model.Name+"/service:"+actual.Service {
					t.Fatal("native UUID lacks explicit workload reference")
				}
				found = true
			}
		}
		if !found || !openShellUUID.MatchString(bound.ID) {
			t.Fatal("invented sandbox mapping")
		}
	}
	for _, file := range []string{"plan.json", "compose.override.json", "deny.json"} {
		b, err := os.ReadFile(filepath.Join(opts.OutputDirectory, openShellGenerations, plan.Generation, file))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "never-persist-this") || strings.Contains(string(b), "never-persist-image-secret") {
			t.Fatal("application secret persisted")
		}
	}
	files, _ := filepath.Glob(filepath.Join(opts.OutputDirectory, "openshell", ".environment-*"))
	if len(files) != 0 {
		t.Fatal("temporary application environment retained")
	}
	previous := r
	for range 2 {
		if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err != nil {
			t.Fatal("down is not repeatable", err)
		}
	}
	if clientRunning || stoppedUnrelated || len(created) != 0 {
		t.Fatal("retirement left owned resources or stopped unrelated container")
	}
	if _, err := os.Stat(d.openShellReceiptPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retirement retained receipt", err)
	}
	opts.Epoch = "re-enrolled"
	plan, err = BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	material, err = MaterializeOpenShellPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyOpenShell(context.Background(), plan, material.OverridePath, nil); err != nil {
		t.Fatal("down/up could not create fresh generation", err)
	}
	replacement, err := d.readOpenShellReceipt()
	if err != nil {
		t.Fatal(err)
	}
	if !clientRunning || replacement.SandboxesRetired || replacement.Generation == previous.Generation || replacement.ClientID == previous.ClientID || len(replacement.Sandboxes) != len(previous.Sandboxes) {
		t.Fatal("down/up reused retired physical receipt")
	}
	for key, bound := range replacement.Sandboxes {
		if bound.ID == previous.Sandboxes[key].ID {
			t.Fatal("down/up reused sandbox UUID")
		}
	}
}

func TestOpenShellMalformedCLIAndPrivateEnvironment(t *testing.T) {
	for _, raw := range []string{`{"id":"a","id":"b"}`, `table sandbox UUID`, `{} {}`} {
		var v openShellStatus
		if decodeOpenShell([]byte(raw), &v) == nil {
			t.Fatal("unstructured/ambiguous CLI data accepted")
		}
	}
	path, err := openShellEnvironmentFile(t.TempDir(), map[string]string{"APP_TOKEN": "private=value"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("environment file not private")
	}
	if _, err := openShellEnvironmentFile(t.TempDir(), map[string]string{"TOKEN": "secret\nINJECT=bad"}); err == nil {
		t.Fatal("multiline CLI environment accepted")
	}
}

func TestOpenShellApplicationEnvironmentAliasesPreserveValuesWithoutCLIOverrides(t *testing.T) {
	values := map[string]string{"PATH": "/app/bin", "HOME": "/home/app", "XDG_CONFIG_HOME": "/app/config", "OPENSHELL_GATEWAY_INSECURE": "true", "SSL_CERT_FILE": "/app/ca.crt", "IOC_OPENSHELL_APP_ENV_0": "app-prefix-collision", "API_KEY": "private=value"}
	path, bindings, err := openShellApplicationEnvironment(t.TempDir(), values)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	aliases := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || !strings.HasPrefix(key, "IOC_OPENSHELL_APP_ENV_") {
			t.Fatal("unsafe CLI environment key")
		}
		aliases[key] = value
	}
	if len(aliases) != len(values) || len(bindings) != len(values) {
		t.Fatal("lost application environment")
	}
	for _, binding := range bindings {
		key, alias, ok := strings.Cut(binding, "=")
		if !ok || aliases[alias] != values[key] {
			t.Fatal("sandbox environment alias lost original value")
		}
	}
	for _, key := range []string{"PATH", "HOME", "XDG_CONFIG_HOME", "OPENSHELL_GATEWAY_INSECURE", "SSL_CERT_FILE"} {
		if _, exists := aliases[key]; exists {
			t.Fatal("application overrides CLI environment")
		}
	}
	if _, _, err := openShellApplicationEnvironment(t.TempDir(), map[string]string{"BAD=KEY": "value"}); err == nil {
		t.Fatal("invalid application environment key accepted")
	}
}

func TestOpenShellShortExternalCertificateDoesNotChurnAndStillBoundsLease(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	policy.ExpiresAt = time.Now().Add(10 * time.Second).UTC()
	path := filepath.Join(t.TempDir(), "identities.json")
	saveIdentity(t, path, ids)
	setup := DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, IdentityFile: path, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}
	fake := &fakeDockerPlatform{model: model, digest: "unchanged", physical: "same-sandboxes"}
	c, err := openDockerController(setup, fake)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	first := readControl(t, c)
	for range 3 {
		if err := c.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	current := readControl(t, c)
	if fake.applies != 1 || current.Generation != first.Generation || current.Revoked {
		t.Fatal("short external certificate caused replacement churn")
	}
	if current.ExpiresAt.After(policy.ExpiresAt) {
		t.Fatal("lease outlived external certificate")
	}
	policy.ExpiresAt = time.Now().Add(-time.Second).UTC()
	if err := c.Reconcile(ctx); err == nil || !readControl(t, c).Revoked {
		t.Fatal("expired external certificate remained active")
	}
	if fake.applies != 1 {
		t.Fatal("expired certificate reached apply")
	}
}

func TestOpenShellPinnedInventorySelectorAndPagination(t *testing.T) {
	_, _, opts, policy := openShellFixture(t)
	d := &DockerRuntime{Setup: DockerSetup{Installation: opts.Installation, Project: "sample", OutputDirectory: opts.OutputDirectory}}
	r := openShellReceipt{ClientID: strings.Repeat("b", 64), Gateway: policy}
	pages := 0
	d.run = func(_ context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
		a := cmd.Args
		if !slices.Contains(a, "--selector") || !slices.Contains(a, "--page-size") || !slices.Contains(a, "--page-token") || slices.Contains(a, "--label-selector") {
			t.Fatal("unpinned inventory flags", a)
		}
		if a[slices.Index(a, "--selector")+1] != openShellOwnerLabel+"="+d.openShellOwner() {
			t.Fatal("unscoped gateway inventory")
		}
		pages++
		if pages == 1 {
			return []byte(`{"sandboxes":[],"next_page_token":"next"}`), nil
		}
		if a[slices.Index(a, "--page-token")+1] != "next" {
			t.Fatal("pagination lost")
		}
		return []byte(`{"sandboxes":[],"next_page_token":""}`), nil
	}
	items, err := d.openShellInventory(context.Background(), r)
	if err != nil || len(items) != 0 || pages != 2 {
		t.Fatal("incomplete inventory", err)
	}
}

func TestOpenShellPhysicalProofRejectsUnconfinedNetworkAndKeyMounts(t *testing.T) {
	_, model, opts, policy := openShellFixture(t)
	uuid := "11111111-2222-4333-8444-555555555555"
	id := strings.Repeat("d", 64)
	image := model.Services["worker"].ImageID
	d := &DockerRuntime{Setup: DockerSetup{OutputDirectory: opts.OutputDirectory, OpenShell: &policy}}
	for _, invalid := range []string{"", "network", "pid", "privileged", "control", "keys", "socket"} {
		d.run = func(_ context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
			if cmd.Args[0] == "info" {
				return []byte("Docker Desktop"), nil
			}
			if cmd.Args[1] == "ls" {
				return []byte(id), nil
			}
			value := map[string]any{"id": id, "image": image, "running": true, "network": "none", "pid": "", "privileged": false, "sandbox": uuid, "started": "2026-11-03T00:00:00Z", "restarts": 0, "mounts": []any{}}
			switch invalid {
			case "network":
				value["network"] = "bridge"
			case "pid":
				value["pid"] = "host"
			case "privileged":
				value["privileged"] = true
			case "control":
				value["mounts"] = []any{map[string]any{"type": "bind", "source": opts.OutputDirectory, "target": "/control", "rw": false}}
			case "keys":
				value["mounts"] = []any{map[string]any{"type": "bind", "source": "/host_mnt" + policy.ConfigDirectory, "target": "/keys", "rw": false}}
			case "socket":
				value["mounts"] = []any{map[string]any{"type": "bind", "source": "/var/run/docker.sock", "target": "/var/run/docker.sock", "rw": true}}
			}
			return json.Marshal(value)
		}
		proof, err := d.verifyOpenShellContainer(context.Background(), uuid, image)
		if invalid == "" {
			if err != nil || proof == "" {
				t.Fatal("valid sandbox rejected", err)
			}
		} else if err == nil {
			t.Fatalf("unsafe sandbox accepted: %s", invalid)
		}
	}
}
