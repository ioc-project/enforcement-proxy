// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	planapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func httpFixture(t *testing.T) (declaration.IdentityConfig, planapi.ComposeModel, planapi.EnvoyOptions) {
	t.Helper()
	ids, err := declaration.DecodeIdentity(strings.NewReader(`mas_id: canonical-mas
workloads:
  - {workload_ref: 'compose:sample/service:coordinator', kind: agent, agent_id: canonical-caller}
  - {workload_ref: 'compose:sample/service:worker', kind: agent, agent_id: canonical-worker}
  - {workload_ref: 'compose:sample/service:toolbox', kind: mcp_server, mcp_server_id: canonical-tools}
external_destinations:
  - {setting: AI_GATEWAY_BASE_URL, agent_id: canonical-provider}
`))
	if err != nil {
		t.Fatal(err)
	}
	model := planapi.ComposeModel{Name: "sample", Services: map[string]planapi.ComposeService{
		"coordinator": {Environment: map[string]string{"AGENT_ROLE": "leader", "A2A_HTTP_URLS": `{"assistant":"http://worker:8000"}`, "AI_GATEWAY_BASE_URL": "https://provider.example/v1"}},
		"worker":      {Environment: map[string]string{"AGENT_ROLE": "assistant", "MCP_SERVER_URL": "http://toolbox:8001/mcp", "AI_GATEWAY_BASE_URL": "https://provider.example/v1"}},
		"toolbox":     {Environment: map[string]string{"MCP_SERVER_HOST": "127.0.0.1", "MCP_SERVER_PORT": "8001"}, NetworkMode: "service:anchor"},
		"gateway":     {NetworkMode: "service:anchor"}, "anchor": {},
	}}
	return ids, model, planapi.EnvoyOptions{Installation: "installation", Epoch: "epoch-one", GatewayService: "gateway", GatewayHost: "envoy", ListenerPort: 8444, OutputDirectory: t.TempDir()}
}

func TestHTTPPlanGeneratesBothConfigsAndWorkloadOverridesFromConnections(t *testing.T) {
	ids, model, opts := httpFixture(t)
	plan, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Routes) != 6 {
		t.Fatalf("expected A2A send/stream, MCP call/control and two LLM routes, got %d", len(plan.Routes))
	}
	specPath := filepath.Join(t.TempDir(), "sidecar-spec.yaml")
	if err := os.WriteFile(specPath, plan.SidecarConfig, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := envoy.ReadRouteTable(specPath, "outbound"); err != nil {
		t.Fatalf("generated spec rejected by actual plugin loader: %v", err)
	}
	for _, route := range plan.Routes {
		if route.MASID != "canonical-mas" || !strings.HasPrefix(route.SourceAgentID, "canonical-") || !strings.HasPrefix(route.DestinationAgentID, "canonical-") {
			t.Fatalf("identity was inferred: %#v", route)
		}
	}
	var bootstrap map[string]any
	if err := json.Unmarshal(plan.EnvoyConfig, &bootstrap); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plan.EnvoyConfig), "noa-") || strings.Contains(string(plan.SidecarConfig), "noa-") {
		t.Fatal("demo-specific topology leaked into renderer")
	}
	resources := bootstrap["static_resources"].(map[string]any)
	listener := resources["listeners"].([]any)[0].(map[string]any)
	hcm := listener["filter_chains"].([]any)[0].(map[string]any)["filters"].([]any)[0].(map[string]any)["typed_config"].(map[string]any)
	found := false
	for _, value := range hcm["http_filters"].([]any) {
		filter := value.(map[string]any)
		if filter["name"] != "envoy.filters.http.golang" {
			continue
		}
		var plugin map[string]string
		if err := json.Unmarshal([]byte(filter["typed_config"].(map[string]any)["plugin_config"].(map[string]any)["value"].(string)), &plugin); err != nil {
			t.Fatal(err)
		}
		found = plugin["activation_generation"] == plan.Generation && plugin["activation_epoch"] == "epoch-one" && plugin["activation_file"] == "/etc/ioc/control/control.json"
	}
	if !found {
		t.Fatal("plugin missing exact generation gate")
	}
	if strings.Contains(string(plan.EnvoyConfig), "provider.example:443:443") {
		t.Fatal("malformed upstream authority")
	}
	worker := plan.Workloads["worker"]
	if worker.Environment["AGENT_ID"] != "canonical-worker" || worker.Environment["MAS_ID"] != "canonical-mas" || !strings.HasPrefix(worker.Environment["MCP_SERVER_URL"], "https://envoy:8444/") {
		t.Fatalf("wrong workload propagation: %#v", worker)
	}
	if model.Services["worker"].Environment["MCP_SERVER_URL"] != "http://toolbox:8001/mcp" {
		t.Fatal("mutated deployment source")
	}
	for _, route := range plan.Routes {
		if route.Protocol == "mcp" && route.Upstream.Host != "127.0.0.1" {
			t.Fatal("shared-network MCP did not use loopback")
		}
	}
	other, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil || !reflect.DeepEqual(plan, other) {
		t.Fatalf("stable input did not produce a no-op: %v", err)
	}
	newEpoch := opts
	newEpoch.Epoch = "replacement-physical-generation"
	replacement, err := planapi.BuildHTTPPlan(ids, model, newEpoch)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.InputFingerprint != plan.InputFingerprint || replacement.Generation == plan.Generation || replacement.SourceSANs["worker"] == plan.SourceSANs["worker"] {
		t.Fatal("epoch failed to fence credentials independently from logical input")
	}
	ids.Workloads[1].AgentID = "new-worker-id"
	updated, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil || updated.Generation == plan.Generation {
		t.Fatalf("ID replacement did not change generation: %v", err)
	}
}

func TestHTTPPlanHTTPSIPUsesIPCertificateIdentity(t *testing.T) {
	ids, model, opts := httpFixture(t)
	model.Services["coordinator"].Environment["AI_GATEWAY_BASE_URL"] = "https://192.0.2.1/v1"
	plan, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(plan.EnvoyConfig, &config); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, raw := range config["static_resources"].(map[string]any)["clusters"].([]any) {
		cluster := raw.(map[string]any)
		if cluster["transport_socket"] == nil {
			continue
		}
		tls := cluster["transport_socket"].(map[string]any)["typed_config"].(map[string]any)
		match := tls["common_tls_context"].(map[string]any)["validation_context"].(map[string]any)["match_typed_subject_alt_names"].([]any)[0].(map[string]any)
		if match["matcher"].(map[string]any)["exact"] == "192.0.2.1" {
			found = true
			if match["san_type"] != "IP_ADDRESS" || tls["sni"] != nil {
				t.Fatal("IP endpoint used DNS identity or SNI")
			}
		}
	}
	if !found {
		t.Fatal("missing HTTPS IP upstream")
	}
}

func TestHTTPPlanRejectsMissingAndUnsafeTopology(t *testing.T) {
	for _, name := range []string{"missing-target-id", "missing-external-id", "url-credentials", "query", "external-a2a", "different-project", "wrong-network", "empty-topology"} {
		t.Run(name, func(t *testing.T) {
			ids, model, opts := httpFixture(t)
			switch name {
			case "missing-target-id":
				ids.Workloads = append(ids.Workloads[:1], ids.Workloads[2:]...)
			case "missing-external-id":
				ids.ExternalDestinations = nil
			case "url-credentials":
				model.Services["coordinator"].Environment["AI_GATEWAY_BASE_URL"] = "https://secret:password@provider.example/v1"
			case "query":
				model.Services["coordinator"].Environment["AI_GATEWAY_BASE_URL"] = "https://provider.example/v1?secret=token"
			case "external-a2a":
				model.Services["coordinator"].Environment["A2A_HTTP_URLS"] = `{"assistant":"http://external.invalid:8000"}`
			case "different-project":
				model.Name = "another"
			case "wrong-network":
				service := model.Services["gateway"]
				service.NetworkMode = ""
				model.Services["gateway"] = service
			case "empty-topology":
				for _, s := range model.Services {
					delete(s.Environment, "A2A_HTTP_URLS")
					delete(s.Environment, "AI_GATEWAY_BASE_URL")
					delete(s.Environment, "MCP_SERVER_URL")
				}
			}
			if _, err := planapi.BuildHTTPPlan(ids, model, opts); err == nil {
				t.Fatal("invalid input produced plan")
			} else if strings.Contains(err.Error(), "password") || strings.Contains(err.Error(), "secret=token") {
				t.Fatal("error leaks input secrets")
			}
		})
	}
}
