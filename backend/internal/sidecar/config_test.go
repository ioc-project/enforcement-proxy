package sidecar

import (
	"testing"
)

func TestParsePluginConfigResolvesOnlyExactConfiguredPath(t *testing.T) {
	cfg, err := ParsePluginConfig([]byte(`{"direction":"outbound","routes":[{"path":"/v1/chat","mas_id":"mas","source_agent_id":"source","destination_agent_id":"destination","protocol":"http","item_kind":"http","operating_model":"black-box"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	metadata, ok := cfg.Resolve("/v1/chat?stream=true")
	if !ok || metadata.MASID != "mas" || metadata.DestinationAgentID != "destination" {
		t.Fatalf("metadata=%#v configured=%t", metadata, ok)
	}
	if _, ok := cfg.Resolve("/v1/chat/completions"); ok {
		t.Fatal("prefix path must not be mediated")
	}
}

func TestParsePluginConfigRejectsInvalidDirectionAndRouteMetadata(t *testing.T) {
	for _, raw := range [][]byte{
		[]byte(`{"direction":"both","routes":[]}`),
		[]byte(`{"direction":"inbound","routes":[{"path":"/v1/chat"}]}`),
	} {
		if _, err := ParsePluginConfig(raw); err == nil {
			t.Fatalf("expected invalid config for %s", raw)
		}
	}
}

func TestRuntimeConfigRequiresExplicitLimitsAndRedactors(t *testing.T) {
	base := map[string]string{
		"CF_ENFORCEMENT_ADDRESS":  "cf.example:443",
		"IOC_REQUEST_STORE_DSN":   "postgres://test",
		"MAX_MEDIATED_BODY_BYTES": "1024",
		"AUDIT_CAPTURE_MAX_BYTES": "512",
		"AUDIT_REDACT_PATTERNS":   `["secret=[^&]+"]`,
	}
	getenv := func(key string) string { return base[key] }
	cfg, err := RuntimeConfigFromEnv(getenv)
	if err != nil || cfg.MaxMediatedBodyBytes != 1024 || cfg.Capture.MaxBytes != 512 || cfg.CF.Address != "cf.example:443" {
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
}
