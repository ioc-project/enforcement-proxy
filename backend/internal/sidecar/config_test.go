package sidecar

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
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

func TestRuntimeConfigRequiresExplicitLimitsAndRedactors(t *testing.T) {
	base := map[string]string{
		"CF_ENFORCEMENT_ADDRESS":        "cf.example:443",
		"AUDIT_JOURNAL_ADDRESS":         "controller:8081",
		"MAX_MEDIATED_BODY_BYTES":       "1024",
		"AUDIT_CAPTURE_MAX_BYTES":       "512",
		"AUDIT_REDACT_PATTERNS":         `["secret=[^&]+"]`,
		"AUDIT_JOURNAL_TLS_CA_FILE":     "/certs/ca.pem",
		"AUDIT_JOURNAL_TLS_CERT_FILE":   "/certs/sidecar.pem",
		"AUDIT_JOURNAL_TLS_KEY_FILE":    "/certs/sidecar.key",
		"AUDIT_JOURNAL_TLS_SERVER_NAME": "journal.internal",
	}
	getenv := func(key string) string { return base[key] }
	cfg, err := RuntimeConfigFromEnv(getenv)
	if err != nil || cfg.MaxMediatedBodyBytes != 1024 || cfg.Capture.MaxBytes != 512 || cfg.CF.Address != "cf.example:443" || cfg.AuditJournalAddress != "controller:8081" {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
	delete(base, "AUDIT_REDACT_PATTERNS")
	if _, err := RuntimeConfigFromEnv(getenv); err == nil {
		t.Fatal("expected missing redactors to fail")
	}
	base["AUDIT_REDACT_PATTERNS"] = "[]"
	if _, err := RuntimeConfigFromEnv(getenv); err != nil {
		t.Fatalf("expected empty pattern array to succeed: %v", err)
	}
	if cfg.FailurePosture != mediation.FailClosed {
		t.Fatalf("default posture=%q", cfg.FailurePosture)
	}
	if cfg.AuditJournalQueueCapacity != 256 || cfg.AuditJournalRPCTimeout != 2*time.Second {
		t.Fatalf("journal defaults: capacity=%d timeout=%s", cfg.AuditJournalQueueCapacity, cfg.AuditJournalRPCTimeout)
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	cfg, err = RuntimeConfigFromEnv(getenv)
	if err != nil || cfg.FailurePosture != mediation.FailOpen {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "unknown"
	if _, err := RuntimeConfigFromEnv(getenv); err == nil {
		t.Fatal("expected invalid failure posture to fail")
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "fail_closed"
	base["AUDIT_JOURNAL_QUEUE_CAPACITY"] = "0"
	if _, err := RuntimeConfigFromEnv(getenv); err == nil {
		t.Fatal("expected invalid journal capacity to fail")
	}
	base["AUDIT_JOURNAL_QUEUE_CAPACITY"] = "32"
	base["AUDIT_JOURNAL_RPC_TIMEOUT"] = "0s"
	if _, err := RuntimeConfigFromEnv(getenv); err == nil {
		t.Fatal("expected invalid journal RPC timeout to fail")
	}
}

func TestRuntimeConfigRequiresAuditJournalMTLSUnlessExplicitLocalDevelopmentMode(t *testing.T) {
	base := map[string]string{
		"CF_ENFORCEMENT_ADDRESS":  "cf.example:443",
		"AUDIT_JOURNAL_ADDRESS":   "controller:8081",
		"MAX_MEDIATED_BODY_BYTES": "1024",
		"AUDIT_CAPTURE_MAX_BYTES": "512",
		"AUDIT_REDACT_PATTERNS":   "[]",
	}
	getenv := func(key string) string { return base[key] }
	if _, err := RuntimeConfigFromEnv(getenv); err == nil {
		t.Fatal("expected missing mTLS configuration to fail")
	}
	base["AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL"] = "true"
	cfg, err := RuntimeConfigFromEnv(getenv)
	if err != nil || !cfg.AuditJournalAllowInsecureLocal {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
}
