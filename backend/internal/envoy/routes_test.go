package envoy

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRouteItemKindVocabulary(t *testing.T) {
	for _, kind := range []string{"tool_call", "l9_message", "http", "mcp.tool_call", "", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			spec := fmt.Sprintf(`mediation: { inbound: { routes: [{ path: /call, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: http, item_kind: %q, operating_model: black-box, upstream_cluster: upstream, source_uri_san: 'spiffe://test/source' }] } }`, kind)
			_, err := ReadRouteTable(writeSidecarSpec(t, spec), "inbound")
			valid := kind == "tool_call" || kind == "l9_message"
			if (err == nil) != valid {
				t.Fatalf("kind=%q err=%v", kind, err)
			}
		})
	}
}

func TestRouteBindingConfiguration(t *testing.T) {
	base := Route{Path: "/call", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "dest", Protocol: "http", ItemKind: "tool_call", OperatingModel: "black-box", SourceURISAN: "spiffe://test/source", UpstreamCluster: "upstream"}
	for _, tc := range []struct {
		name   string
		change func(*Route)
		valid  bool
	}{
		{"authenticated", func(r *Route) {}, true},
		{"missing cluster", func(r *Route) { r.UpstreamCluster = "" }, false},
		{"missing identity", func(r *Route) { r.SourceURISAN = "" }, false},
		{"relative identity", func(r *Route) { r.SourceURISAN = "source" }, false},
		{"ambiguous mode", func(r *Route) { r.AllowInsecureLocal = true }, false},
		{"explicit local mode", func(r *Route) { r.SourceURISAN = ""; r.AllowInsecureLocal = true }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := base
			tc.change(&route)
			if err := (RouteTable{Routes: []Route{route}}).validate(); (err == nil) != tc.valid {
				t.Fatalf("err=%v", err)
			}
		})
	}
	local := base
	local.SourceURISAN, local.AllowInsecureLocal = "", true
	if err := local.ValidatePeer(PeerInfo{UpstreamCluster: "upstream"}); err != nil {
		t.Fatal(err)
	}
	if err := local.ValidatePeer(PeerInfo{UpstreamCluster: "other"}); err == nil {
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
	cfg, err := ReadRouteTable(path, "outbound")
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
	if _, err := ReadRouteTable(filepath.Join(t.TempDir(), "missing.yaml"), "inbound"); err == nil {
		t.Fatal("expected missing spec to fail")
	}
	for _, spec := range []string{
		`not: [valid`,
		`mediation: { inbound: { routes: [{ path: invalid }] } }`,
		`mediation: { inbound: { routes: [{ path: /same, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: http, item_kind: tool_call, operating_model: black-box }, { path: /same, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: http, item_kind: tool_call, operating_model: black-box }] } }`,
	} {
		if _, err := ReadRouteTable(writeSidecarSpec(t, spec), "inbound"); err == nil {
			t.Fatalf("expected invalid spec to fail: %s", spec)
		}
	}
	if _, err := ReadRouteTable(writeSidecarSpec(t, `mediation: { inbound: { routes: [] } }`), "both"); err == nil {
		t.Fatal("expected invalid direction to fail")
	}
}

func TestReadRouteTableAllowsNoRoutesForDirection(t *testing.T) {
	cfg, err := ReadRouteTable(writeSidecarSpec(t, `mediation: { inbound: { routes: [] }, outbound: { routes: [] } }`), "inbound")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Resolve("/not-configured"); ok {
		t.Fatal("empty route table must bypass")
	}
}

func TestExampleSidecarSpecDeclaresMediatedRoutesForBothDirections(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", "..", ".."))
	spec := filepath.Join(root, "deployments", "compose", "enforcement-proxy-runtime", "sidecar-spec.yaml.sample")
	if _, err := os.Stat(spec); os.IsNotExist(err) {
		t.Skip("deployment example is not present in the backend-only container build")
	}
	for _, direction := range []string{"inbound", "outbound"} {
		table, err := ReadRouteTable(spec, direction)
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
		if _, err := ReadRouteTable(writeSidecarSpec(t, spec), "outbound"); err == nil {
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
		route := Route{Path: "/call", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "dest", Protocol: tc.protocol, ItemKind: "tool_call", OperatingModel: "white-box", SourceURISAN: "spiffe://test/source", UpstreamCluster: "upstream", ActivityContext: tc.mode}
		if err := (RouteTable{Routes: []Route{route}}).validate(); (err == nil) != tc.valid {
			t.Fatalf("mode=%s protocol=%s err=%v", tc.mode, tc.protocol, err)
		}
	}
}
