// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package routing_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	routing "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/routing"
)

func TestRouteItemKindVocabulary(t *testing.T) {
	for _, kind := range []string{"tool_call", "l9_message", "http", "mcp.tool_call", "", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			spec := fmt.Sprintf(`mediation: { inbound: { routes: [{ path: /call, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: http, item_kind: %q, operating_model: black-box, upstream_cluster: upstream, source_uri_san: 'spiffe://test/source' }] } }`, kind)
			_, err := routing.ReadRouteTable(writeSidecarSpec(t, spec), "inbound")
			valid := kind == "tool_call" || kind == "l9_message"
			if (err == nil) != valid {
				t.Fatalf("kind=%q err=%v", kind, err)
			}
		})
	}
}

func TestRouteBindingConfiguration(t *testing.T) {
	base := routing.Route{Path: "/call", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "dest", Protocol: "http", ItemKind: "tool_call", OperatingModel: "black-box", SourceURISAN: "spiffe://test/source", UpstreamCluster: "upstream"}
	for _, tc := range []struct {
		name   string
		change func(*routing.Route)
		valid  bool
	}{
		{"authenticated", func(r *routing.Route) {}, true},
		{"retired boundary profile", func(r *routing.Route) { r.ActivityProfile = "boundary" }, false},
		{"missing cluster", func(r *routing.Route) { r.UpstreamCluster = "" }, false},
		{"missing identity", func(r *routing.Route) { r.SourceURISAN = "" }, false},
		{"relative identity", func(r *routing.Route) { r.SourceURISAN = "source" }, false},
		{"ambiguous mode", func(r *routing.Route) { r.AllowInsecureLocal = true }, false},
		{"explicit local mode", func(r *routing.Route) { r.SourceURISAN = ""; r.AllowInsecureLocal = true }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := base
			tc.change(&route)
			if err := (routing.RouteTable{Routes: []routing.Route{route}}).Validate(); (err == nil) != tc.valid {
				t.Fatalf("err=%v", err)
			}
		})
	}
	local := base
	local.SourceURISAN, local.AllowInsecureLocal = "", true
	if err := local.ValidatePeer(routing.PeerInfo{UpstreamCluster: "upstream"}); err != nil {
		t.Fatal(err)
	}
	if err := local.ValidatePeer(routing.PeerInfo{UpstreamCluster: "other"}); err == nil {
		t.Fatal("local mode bypassed destination binding")
	}
}

func TestReadRouteTableSelectsOnlyRequestedDirection(t *testing.T) {
	path := writeSidecarSpec(t, `
mediation:
  inbound:
    routes:
      - path: /inbound
        upstream_cluster: upstream
        source_uri_san: spiffe://test/source
        mas_id: inbound-mas
        source_agent_id: source
        destination_agent_id: destination
        protocol: http
        item_kind: tool_call
        operating_model: black-box
  outbound:
    routes:
      - path: /outbound
        upstream_cluster: upstream
        source_uri_san: spiffe://test/source
        mas_id: outbound-mas
        source_agent_id: source
        destination_agent_id: destination
        protocol: http
        item_kind: tool_call
        operating_model: black-box
`)
	cfg, err := routing.ReadRouteTable(path, "outbound")
	if err != nil {
		t.Fatal(err)
	}
	metadata, ok := cfg.Resolve("/outbound?stream=true")
	if !ok || metadata.MASID != "outbound-mas" || metadata.DestinationAgentID != "destination" {
		t.Fatalf("metadata=%#v configured=%t", metadata, ok)
	}
	if _, ok := cfg.Resolve("/inbound"); ok {
		t.Fatal("route from another direction must not be mediated")
	}
}

func TestReadRouteTableRejectsMissingInvalidAndDuplicateRoutes(t *testing.T) {
	if _, err := routing.ReadRouteTable(filepath.Join(t.TempDir(), "missing.yaml"), "inbound"); err == nil {
		t.Fatal("expected missing spec to fail")
	}
	for _, spec := range []string{
		`not: [valid`,
		`mediation: { inbound: { routes: [{ path: invalid }] } }`,
		`mediation: { inbound: { routes: [{ path: /same, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: http, item_kind: tool_call, operating_model: black-box }, { path: /same, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: http, item_kind: tool_call, operating_model: black-box }] } }`,
	} {
		if _, err := routing.ReadRouteTable(writeSidecarSpec(t, spec), "inbound"); err == nil {
			t.Fatalf("expected invalid spec to fail: %s", spec)
		}
	}
	if _, err := routing.ReadRouteTable(writeSidecarSpec(t, `mediation: { inbound: { routes: [] } }`), "both"); err == nil {
		t.Fatal("expected invalid direction to fail")
	}
}

func TestReadRouteTableAllowsNoRoutesForDirection(t *testing.T) {
	cfg, err := routing.ReadRouteTable(writeSidecarSpec(t, `mediation: { inbound: { routes: [] }, outbound: { routes: [] } }`), "inbound")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Resolve("/not-configured"); ok {
		t.Fatal("empty route table must bypass")
	}
}

func TestExampleSidecarSpecDeclaresMediatedRoutesForBothDirections(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", "..", "..", "..", "..", ".."))
	spec := filepath.Join(root, "deployments", "compose", "enforcement-proxy-runtime", "sidecar-spec.yaml.sample")
	if _, err := os.Stat(spec); os.IsNotExist(err) {
		t.Skip("deployment example is not present in the backend-only container build")
	}
	for _, direction := range []string{"inbound", "outbound"} {
		table, err := routing.ReadRouteTable(spec, direction)
		if err != nil {
			t.Fatalf("read %s route table: %v", direction, err)
		}
		if len(table.Routes) == 0 {
			t.Fatalf("example %s table has no explicitly configured routes", direction)
		}
	}
}

func TestReadRouteTableRejectsUnknownFieldsAndMissingSelectedDirection(t *testing.T) {
	for _, spec := range []string{
		`mediaton: { inbound: { routes: [] } }`,
		`mediation: { inbound: { routes: [] } }`,
	} {
		if _, err := routing.ReadRouteTable(writeSidecarSpec(t, spec), "outbound"); err == nil {
			t.Fatalf("expected invalid spec to fail: %s", spec)
		}
	}
}

func writeSidecarSpec(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sidecar-spec.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestActivityContextModesAreBoundToTheirProtocol(t *testing.T) {
	for _, tc := range []struct {
		mode, protocol string
		valid          bool
	}{
		{"a2a_observe", "a2a", true}, {"mcp_observe", "mcp", true}, {"http", "llm", true},
		{"mcp_observe", "a2a", false}, {"a2a_observe", "mcp", false}, {"typo", "http", false},
	} {
		route := routing.Route{Path: "/call", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "dest", Protocol: tc.protocol, ItemKind: "tool_call", OperatingModel: "white-box", SourceURISAN: "spiffe://test/source", UpstreamCluster: "upstream", ActivityContext: tc.mode}
		if err := (routing.RouteTable{Routes: []routing.Route{route}}).Validate(); (err == nil) != tc.valid {
			t.Fatalf("mode=%s protocol=%s err=%v", tc.mode, tc.protocol, err)
		}
	}
}

func TestLocalWorkloadBindingRequiresCurrentPodAndPhysicalOrigin(t *testing.T) {
	d := t.TempDir()
	identity := routing.WorkloadIdentity{MASID: "mas", SourceAgentID: "src", Namespace: "team", ServiceAccount: "agent", DeploymentUID: "dep"}
	raw, _ := json.Marshal(routing.LocalWorkloadBinding{BindingUID: "binding", ConfigurationHash: "hash", Identity: identity, Pods: map[string][]string{"pod-1": {"10.0.0.2", "fd00::2"}}})
	for name, value := range map[string]string{"binding": string(raw), "uid": "pod-1", "namespace": "team", "hash": "hash"} {
		if err := os.WriteFile(filepath.Join(d, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reader := routing.LocalIdentityReader{BindingPath: filepath.Join(d, "binding"), UIDPath: filepath.Join(d, "uid"), NamespacePath: filepath.Join(d, "namespace"), HashPath: filepath.Join(d, "hash")}
	route := routing.Route{SourceMode: "istio_local_workload", LocalWorkload: &identity, UpstreamCluster: "exact"}
	for _, tc := range []struct {
		name, address string
		ok            bool
	}{{"pod", "10.0.0.2:123", true}, {"ipv6", "[fd00::2]:123", true}, {"loopback", "127.0.0.1:123", true}, {"remote", "10.0.0.3:123", false}, {"absent", "", false}, {"bad", "10.0.0.2", false}} {
		t.Run(tc.name, func(t *testing.T) {
			peer := reader.Bind(routing.PeerInfo{PhysicalRemoteAddress: tc.address, UpstreamCluster: "exact"})
			if (route.ValidatePeer(peer) == nil) != tc.ok {
				t.Fatalf("peer=%+v", peer)
			}
		})
	}
	for _, tc := range []struct{ file, value string }{{"uid", "replacement"}, {"uid", "pod-1"}, {"binding", `{}`}} {
		os.WriteFile(filepath.Join(d, tc.file), []byte(tc.value), 0600)
		if tc.value != "pod-1" && route.ValidatePeer(reader.Bind(routing.PeerInfo{PhysicalRemoteAddress: "10.0.0.2:123", UpstreamCluster: "exact"})) == nil {
			t.Fatal("stale or revoked approval accepted")
		}
	}
}

func TestLocalSourceModeIsOutboundOnlyAndExplicit(t *testing.T) {
	base := routing.Route{Path: "/call", MASID: "mas", SourceAgentID: "src", DestinationAgentID: "dst", Protocol: "http", ItemKind: "tool_call", OperatingModel: "blackbox", UpstreamCluster: "outbound|8080||peer.team.svc.cluster.local", SourceMode: "istio_local_workload", LocalWorkload: &routing.WorkloadIdentity{MASID: "mas", SourceAgentID: "src", Namespace: "team", ServiceAccount: "agent", DeploymentUID: "dep"}}
	for _, tc := range []struct {
		name, direction string
		change          func(*routing.Route)
		ok              bool
	}{{"valid", "outbound", func(*routing.Route) {}, true}, {"inbound", "inbound", func(*routing.Route) {}, false}, {"tls", "outbound", func(r *routing.Route) { r.SourceURISAN = "spiffe://test/source" }, false}, {"insecure", "outbound", func(r *routing.Route) { r.AllowInsecureLocal = true }, false}, {"implicit", "outbound", func(r *routing.Route) { r.SourceMode = "" }, false}, {"unknown", "outbound", func(r *routing.Route) { r.SourceMode = "guess" }, false}, {"missing", "outbound", func(r *routing.Route) { r.LocalWorkload = nil }, false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.change(&r)
			if ((routing.RouteTable{Direction: tc.direction, Routes: []routing.Route{r}}).Validate() == nil) != tc.ok {
				t.Fatal("wrong validation")
			}
		})
	}
}

func TestLocalRoutesSelectRepeatedPathByNativeCluster(t *testing.T) {
	identity := &routing.WorkloadIdentity{MASID: "mas", SourceAgentID: "src", Namespace: "team", ServiceAccount: "agent", DeploymentUID: "dep"}
	first := routing.Route{Path: "/message:send", MASID: "mas", SourceAgentID: "src", DestinationAgentID: "one", Protocol: "a2a", ItemKind: "l9_message", OperatingModel: "white-box", UpstreamCluster: "outbound|8000||one.team.svc.cluster.local", SourceMode: "istio_local_workload", LocalWorkload: identity}
	second := first
	second.DestinationAgentID = "two"
	second.UpstreamCluster = "outbound|8000||two.team.svc.cluster.local"
	table := routing.RouteTable{Direction: "outbound", Routes: []routing.Route{first, second}}
	if err := table.Validate(); err != nil {
		t.Fatal(err)
	}
	route, ok := table.Match("/message:send?stream=true", second.UpstreamCluster)
	if !ok || route.DestinationAgentID != "two" {
		t.Fatalf("route=%+v configured=%v", route, ok)
	}
	// A known path with an unexpected native destination must still be mediated
	// and rejected by peer validation, rather than silently bypassing the filter.
	route, ok = table.Match("/message:send", "outbound|8000||attacker.team.svc.cluster.local")
	if !ok || route.ValidatePeer(routing.PeerInfo{UpstreamCluster: "attacker", LocalWorkload: identity}) == nil {
		t.Fatal("unexpected destination bypassed mediation")
	}
	table.Routes = append(table.Routes, first)
	if table.Validate() == nil {
		t.Fatal("duplicate path and cluster accepted")
	}
}

func TestInboundVariantsUseValidatedNativeSourceIdentity(t *testing.T) {
	first := routing.Route{Path: "/mcp", MASID: "mas", SourceAgentID: "one", DestinationAgentID: "tools", Protocol: "mcp", ItemKind: "tool_call", OperatingModel: "white-box", ActivityProfile: "external", ActivityContext: "mcp_observe", SourceURISAN: "spiffe://cluster.local/ns/team/sa/one", UpstreamCluster: "inbound|8001||"}
	second := first
	second.SourceAgentID = "two"
	second.SourceURISAN = "spiffe://cluster.local/ns/team/sa/two"
	table := routing.RouteTable{Direction: "inbound", Routes: []routing.Route{first, second}}
	if err := table.Validate(); err != nil {
		t.Fatal(err)
	}
	route, ok := table.MatchPeer("/mcp", routing.PeerInfo{CertificateValidated: true, URISANs: []string{second.SourceURISAN}, UpstreamCluster: second.UpstreamCluster})
	if !ok || route.SourceAgentID != "two" {
		t.Fatal("validated source selected wrong canonical ID")
	}
	route, ok = table.MatchPeer("/mcp", routing.PeerInfo{CertificateValidated: false, URISANs: []string{second.SourceURISAN}, UpstreamCluster: second.UpstreamCluster})
	if !ok || route.ValidatePeer(routing.PeerInfo{UpstreamCluster: second.UpstreamCluster}) == nil {
		t.Fatal("unverified source bypassed configured protection")
	}
	table.Routes = append(table.Routes, second)
	if table.Validate() == nil {
		t.Fatal("duplicate native peer route accepted")
	}
}
