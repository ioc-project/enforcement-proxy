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
	"time"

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
	if hcm["proxy_100_continue"] != false {
		t.Fatal("generated gateway can forward informational response headers outside the response gate")
	}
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

func TestHTTPPlanRouteTimeoutFollowsTheLease(t *testing.T) {
	ids, model, opts := httpFixture(t)
	for lease, want := range map[time.Duration][]string{
		0:                 {`"timeout": "240s"`},
		30 * time.Second:  {`"timeout": "240s"`},
		330 * time.Second: {`"timeout": "540s"`, `"stream_idle_timeout": "540s"`},
	} {
		opts.Lease = lease
		plan, err := planapi.BuildHTTPPlan(ids, model, opts)
		if err != nil {
			t.Fatal(err)
		}
		config := string(plan.EnvoyConfig)
		for _, text := range want {
			if !strings.Contains(config, text) {
				t.Fatalf("lease %s: missing %s", lease, text)
			}
		}
		if lease <= 30*time.Second && strings.Contains(config, "stream_idle_timeout") {
			t.Fatalf("lease %s must keep Envoy's own idle timeout", lease)
		}
	}
}

func TestHTTPPlanDisablesSessionResumptionForStrictClientIdentity(t *testing.T) {
	ids, model, opts := httpFixture(t)
	plan, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	var bootstrap struct {
		StaticResources struct {
			Listeners []struct {
				FilterChains []struct {
					TransportSocket struct {
						TypedConfig struct {
							Type                     string `json:"@type"`
							RequireClientCertificate bool   `json:"require_client_certificate"`
							DisableStateless         bool   `json:"disable_stateless_session_resumption"`
							DisableStateful          bool   `json:"disable_stateful_session_resumption"`
							CommonTLSContext         struct {
								ValidationContext struct {
									TrustedCA struct {
										Filename string `json:"filename"`
									} `json:"trusted_ca"`
								} `json:"validation_context"`
							} `json:"common_tls_context"`
						} `json:"typed_config"`
					} `json:"transport_socket"`
				} `json:"filter_chains"`
			} `json:"listeners"`
		} `json:"static_resources"`
	}
	if err := json.Unmarshal(plan.EnvoyConfig, &bootstrap); err != nil {
		t.Fatal(err)
	}
	listeners := bootstrap.StaticResources.Listeners
	if len(listeners) != 1 || len(listeners[0].FilterChains) != 1 {
		t.Fatal("missing generated mTLS chain")
	}
	tls := listeners[0].FilterChains[0].TransportSocket.TypedConfig
	if tls.Type != "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext" || !tls.RequireClientCertificate || tls.CommonTLSContext.ValidationContext.TrustedCA.Filename != "/etc/envoy/ca.crt" {
		t.Fatal("generated listener lost required client-certificate validation")
	}
	if !tls.DisableStateless || !tls.DisableStateful {
		t.Fatalf("strict peer binding requires fresh certificate validation: stateless_disabled=%v stateful_disabled=%v", tls.DisableStateless, tls.DisableStateful)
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

func TestGeneratedProtectedPolicyBindsOperationalCallsToPhysicalCaller(t *testing.T) {
	ids, model, opts := httpFixture(t)
	coordinator := model.Services["coordinator"]
	coordinator.Environment["OTLP_HTTP_ENDPOINT"] = "http://collector:4318"
	coordinator.Environment["NOA_MODERATOR_URL"] = "http://worker:8000"
	model.Services["coordinator"] = coordinator
	mcp := model.Services["toolbox"]
	mcp.Environment["OTLP_HTTP_ENDPOINT"] = "http://collector:4318"
	model.Services["toolbox"] = mcp
	plan, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(path, plan.SidecarConfig, 0600); err != nil {
		t.Fatal(err)
	}
	table, err := envoy.ReadRouteTable(path, "outbound")
	if err != nil {
		t.Fatal(err)
	}
	if table.UnmatchedAction != "deny" || len(table.ControlRoutes) != 8 {
		t.Fatal("generated policy lost its default deny or exact operational capabilities")
	}
	for _, route := range plan.ControlRoutes {
		source := "coordinator"
		if strings.Contains(route.Path, "/telemetry/") && route.SourceURISAN == plan.SourceSANs["toolbox"] {
			source = "toolbox"
		}
		if route.SourceURISAN != plan.SourceSANs[source] {
			t.Fatal("operational source is not the current physical credential")
		}
		peer := envoy.PeerInfo{UpstreamCluster: route.UpstreamCluster, CertificateValidated: true, URISANs: []string{route.SourceURISAN}}
		if !table.MatchControlPeer(route.Method, route.Path, peer) {
			t.Fatal("valid operational call not admitted")
		}
		peer.URISANs = []string{"spiffe://ioc.local/different-caller"}
		if table.MatchControlPeer(route.Method, route.Path, peer) {
			t.Fatal("another physical caller can reuse this operational route")
		}
	}
	for _, name := range []string{"coordinator", "toolbox"} {
		env := plan.Workloads[name].Environment
		if !strings.HasPrefix(env["OTLP_HTTP_ENDPOINT"], "https://envoy:8444/ioc/") || env["OTEL_EXPORTER_OTLP_CLIENT_KEY"] != "/credentials/client.key" {
			t.Fatal("telemetry can escape the mutually authenticated gateway")
		}
	}
}

func TestHTTPPlanReplacesPreResponseFenceGeneration(t *testing.T) {
	ids, model, opts := httpFixture(t)
	plan, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	// Historical protected-http-v1 identities for this fixed fixture. Reusing
	// either leaves the controller on the old immutable bootstrap instead of
	// detecting changed input and publishing a replacement generation.
	if plan.Generation == "da5223c191619fde96aff3f2724e2909" || plan.InputFingerprint == "e6604c72a1cc2d2459cf5629e0d5839c" {
		t.Fatal("response fence reuses the pre-fence generation or input identity")
	}
}

func TestSharedSourceHasOnlyAgentSpecificRoutes(t *testing.T) {
	ids, model, opts := httpFixture(t)
	caller := &ids.Workloads[0]
	caller.AgentID = ""
	caller.AgentIDs = map[string]string{"supervisor": "id-1", "researcher": "id-2", "analyst": "id-3"}
	plan, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	env := plan.Workloads["coordinator"].Environment
	if env["AGENT_ID"] != "" || env["AI_GATEWAY_BASE_URL"] != "" || env["A2A_HTTP_URLS"] != "" {
		t.Fatal("default source or endpoint remains")
	}
	var bundles map[string]map[string]string
	if err := json.Unmarshal([]byte(env["IOC_AGENT_ROUTES"]), &bundles); err != nil {
		t.Fatal(err)
	}
	if len(bundles) != 3 {
		t.Fatal("missing agent routes")
	}
	for key, id := range caller.AgentIDs {
		prefix := "/agents/" + key + "/"
		if bundles[key]["AGENT_ID"] != id || !strings.Contains(bundles[key]["AI_GATEWAY_BASE_URL"], prefix) || !strings.Contains(bundles[key]["A2A_HTTP_URLS"], prefix) {
			t.Fatal("incorrect logical agent endpoints")
		}
		count := 0
		for _, r := range plan.Routes {
			if !strings.Contains(r.Path, prefix) {
				continue
			}
			if r.SourceAgentID != id || r.SourceURISAN != plan.SourceSANs["coordinator"] {
				t.Fatal("source differs from declared membership")
			}
			count++
		}
		if count != 3 {
			t.Fatalf("got %d routes for %s", count, key)
		}
	}
	spec := filepath.Join(t.TempDir(), "sidecar.yaml")
	if err := os.WriteFile(spec, plan.SidecarConfig, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := envoy.ReadRouteTable(spec, "outbound"); err != nil {
		t.Fatal(err)
	}
	caller.AgentIDs["analyst"] = "replacement-id"
	next, err := planapi.BuildHTTPPlan(ids, model, opts)
	if err != nil || next.Generation == plan.Generation || next.InputFingerprint == plan.InputFingerprint {
		t.Fatal("membership change must invalidate generation")
	}
	ids.Workloads[1].AgentID = ""
	ids.Workloads[1].AgentIDs = map[string]string{"a": "a", "b": "b"}
	if _, err := planapi.BuildHTTPPlan(ids, model, opts); err == nil || !strings.Contains(err.Error(), "shared destination") {
		t.Fatalf("ambiguous destination: %v", err)
	}
}

func TestDockerHostCollectorUsesIPv4OnlyForHostAlias(t *testing.T) {
	ids, model, opts := httpFixture(t)
	model.Services["coordinator"].Environment["OTLP_HTTP_ENDPOINT"] = "http://host.docker.internal:4318"
	for _, gateway := range []string{"", "192.0.2.1"} {
		opts.HostGateway = gateway
		plan, err := planapi.BuildHTTPPlan(ids, model, opts)
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Resources struct {
				Clusters []struct {
					Family string          `json:"dns_lookup_family"`
					Load   json.RawMessage `json:"load_assignment"`
				} `json:"clusters"`
			} `json:"static_resources"`
		}
		if err := json.Unmarshal(plan.EnvoyConfig, &config); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, cluster := range config.Resources.Clusters {
			host := strings.Contains(string(cluster.Load), "host.docker.internal")
			if host != (cluster.Family == "V4_ONLY") {
				t.Fatalf("unexpected DNS policy %q for %s", cluster.Family, cluster.Load)
			}
			found = found || host
		}
		if found != (gateway == "") {
			t.Fatalf("unexpected host alias for gateway %q", gateway)
		}
	}
}
