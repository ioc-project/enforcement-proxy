// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	planapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func TestOpenShellPlanCanonicalReplicasAndExactRoutes(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	first, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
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
	scaled, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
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
	restarted, err := planapi.BuildOpenShellPlan(ids, model, otherEpoch, policy)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.InputFingerprint != scaled.InputFingerprint || restarted.Generation == scaled.Generation {
		t.Fatal("epoch incorrectly became logical input or reused generation")
	}
	for _, w := range restarted.OpenShell.Sandboxes {
		if regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`).MatchString(w.Name) {
			t.Fatal("planned name masquerades as authenticated UUID")
		}
	}
}

func TestOpenShellClientDoesNotDuplicateBaseSecurityLists(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	base := model.Services[planapi.OpenShellClient]
	base.SecurityOpt = []string{"no-new-privileges:true"}
	base.CapDrop = []string{"ALL"}
	base.Tmpfs = []string{"/tmp:rw,noexec,nosuid,size=32m,mode=1777"}
	model.Services[planapi.OpenShellClient] = base
	plan, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	var override map[string]map[string]map[string]any
	if err := json.Unmarshal(plan.ComposeOverride, &override); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"security_opt", "cap_drop", "tmpfs"} {
		if _, exists := override["services"][planapi.OpenShellClient][key]; exists {
			t.Fatal("Compose merge duplicates base security list", key)
		}
	}
}

func TestOpenShellAliasesShareAuthorizationRoutesButKeepApplicationNames(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	model.Services["coordinator"].Environment["A2A_HTTP_URLS"] = `{"primary":"http://worker:8000","secondary":"http://worker:8000","other-path":"http://worker:8000/other"}`
	plan, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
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
	repeated, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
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
	first, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	opts.Epoch = "replacement-writer"
	replacement, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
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
				plan, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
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
	for _, change := range []func(*declaration.IdentityConfig, *planapi.ComposeModel){
		func(_ *declaration.IdentityConfig, m *planapi.ComposeModel) {
			s := m.Services["worker"]
			s.Unsupported = []string{"privileged"}
			m.Services["worker"] = s
		},
		func(_ *declaration.IdentityConfig, m *planapi.ComposeModel) {
			s := m.Services["worker"]
			s.Volumes = []planapi.VolumeMount{{Type: "bind", Source: "/data", Target: "/data", ReadOnly: false}}
			m.Services["worker"] = s
		},
		func(_ *declaration.IdentityConfig, m *planapi.ComposeModel) {
			s := m.Services["worker"]
			s.Healthcheck.Disable = true
			m.Services["worker"] = s
		},
		func(_ *declaration.IdentityConfig, m *planapi.ComposeModel) {
			m.Services["worker"].Healthcheck.Test = []string{"CMD-SHELL", "exit 0"}
		},
		func(_ *declaration.IdentityConfig, m *planapi.ComposeModel) {
			s := m.Services["worker"]
			n := 0
			s.Scale = &n
			m.Services["worker"] = s
		},
		func(i *declaration.IdentityConfig, _ *planapi.ComposeModel) { i.ExternalDestinations = nil },
		func(_ *declaration.IdentityConfig, m *planapi.ComposeModel) {
			m.Services["worker"].Environment["MCP_SERVER_URL"] = "http://unknown:8001/mcp"
		},
		func(_ *declaration.IdentityConfig, m *planapi.ComposeModel) {
			m.Services["worker"].Environment["OTLP_HTTP_ENDPOINT"] = "https://provider.example/v1/traces"
		},
	} {
		ids, model, opts, policy := openShellFixture(t)
		change(&ids, &model)
		if _, err := planapi.BuildOpenShellPlan(ids, model, opts, policy); err == nil {
			t.Fatal("unsupported or ambiguous input accepted")
		}
	}
	var service planapi.ComposeService
	if err := json.Unmarshal([]byte(`{"image":"app","privileged":true,"deploy":{"resources":{"limits":{"memory":"1G"}}}}`), &service); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(service.Unsupported, "privileged") || !slices.Contains(service.Unsupported, "deploy.resources") {
		t.Fatal("unknown Compose semantics silently discarded")
	}
}

func TestOpenShellComposeValuesDecodeOnceWithoutChangingSource(t *testing.T) {
	original := planapi.ComposeService{
		Entrypoint:  []string{"/bin/sh", "-c", `echo $${PORT}`},
		Command:     []string{`literal$$value$$$$end`, `$PORT`},
		Healthcheck: &planapi.ComposeHealthcheck{Test: []string{"CMD-SHELL", `test "$${PORT}" = 8080`}},
		Environment: map[string]string{"PORT": "8080", "SECRET": "literal$$value$$$$end"},
	}
	decoded := planapi.OpenShellComposeValues(original)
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
		service := planapi.OpenShellComposeValues(planapi.ComposeService{Entrypoint: values, Command: values})
		if !reflect.DeepEqual(service.Entrypoint, values) || !reflect.DeepEqual(service.Command, values) {
			t.Fatal("lost nil versus explicit empty command semantics")
		}
	}
}

func TestOpenShellStartupGroupsWaitForAllDependencyReplicas(t *testing.T) {
	workloads := map[string]planapi.OpenShellWorkload{
		"agent-0":  {Service: "agent", Dependencies: []string{"mcp"}},
		"mcp-1":    {Service: "mcp"},
		"mcp-0":    {Service: "mcp"},
		"caller-0": {Service: "caller", Dependencies: []string{"agent"}},
	}
	groups, err := planapi.OpenShellStartupGroups(workloads)
	want := [][]string{{"mcp-0", "mcp-1"}, {"agent-0"}, {"caller-0"}}
	if err != nil || !reflect.DeepEqual(groups, want) {
		t.Fatal("startup did not respect complete dependency services", groups, err)
	}
	workloads["mcp-0"] = planapi.OpenShellWorkload{Service: "mcp", Dependencies: []string{"agent"}}
	if _, err := planapi.OpenShellStartupGroups(workloads); err == nil {
		t.Fatal("cyclic startup accepted")
	}
	delete(workloads, "mcp-0")
	delete(workloads, "mcp-1")
	if _, err := planapi.OpenShellStartupGroups(workloads); err == nil {
		t.Fatal("missing startup dependency accepted")
	}
}

func TestOpenShellPlanRejectsUnsupportedDependencySemantics(t *testing.T) {
	optional := false
	for _, dependency := range []planapi.ComposeDependency{
		{Condition: "service_started"},
		{Condition: "service_completed_successfully"},
		{Condition: "service_healthy", Required: &optional},
		{Condition: "service_healthy", Restart: true},
	} {
		ids, model, opts, policy := openShellFixture(t)
		worker := model.Services["worker"]
		worker.DependsOn = map[string]planapi.ComposeDependency{"coordinator": dependency}
		model.Services["worker"] = worker
		if _, err := planapi.BuildOpenShellPlan(ids, model, opts, policy); err == nil {
			t.Fatal("unsupported dependency behavior silently discarded", dependency)
		}
	}
	ids, model, opts, policy := openShellFixture(t)
	worker, coordinator := model.Services["worker"], model.Services["coordinator"]
	worker.DependsOn = map[string]planapi.ComposeDependency{"coordinator": {Condition: "service_healthy"}}
	coordinator.DependsOn = map[string]planapi.ComposeDependency{"worker": {Condition: "service_healthy"}}
	model.Services["worker"], model.Services["coordinator"] = worker, coordinator
	if _, err := planapi.BuildOpenShellPlan(ids, model, opts, policy); err == nil {
		t.Fatal("cyclic Compose dependencies accepted")
	}
}

func TestOpenShellMCPRequiresSingleReplica(t *testing.T) {
	for _, field := range []string{"scale", "deploy.replicas", "both"} {
		for _, count := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/%d", field, count), func(t *testing.T) {
				ids, model, opts, policy := openShellFixture(t)
				service := model.Services["toolbox"]
				if field != "deploy.replicas" {
					service.Scale = &count
				}
				if field != "scale" {
					service.Deploy.Replicas = &count
				}
				model.Services["toolbox"] = service
				plan, err := planapi.BuildOpenShellPlan(ids, model, opts, policy)
				if count == 1 {
					if err != nil {
						t.Fatal(err)
					}
					if _, ok := plan.OpenShell.Sandboxes["toolbox-0"]; !ok {
						t.Fatal("single MCP replica missing")
					}
				} else if err == nil || !strings.Contains(err.Error(), "MCP service toolbox requires exactly one replica") || plan.OpenShell != nil {
					t.Fatalf("stateful MCP replicas must fail planning before provisioning: %v", err)
				}
			})
		}
	}
}
