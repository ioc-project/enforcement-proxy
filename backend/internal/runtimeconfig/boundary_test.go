package runtimeconfig

import "testing"

func TestBoundaryConfigurationRejectsMissingEndpointAndInvalidBudgets(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:443", "AUDIT_JOURNAL_ADDRESS": "journal:9000", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true", "MAX_MEDIATED_BODY_BYTES": "100", "AUDIT_CAPTURE_MAX_BYTES": "20", "AUDIT_REDACT_PATTERNS": "[]", "BOUNDARY_ACTIVITY_ENABLED": "true"}
	get := func(k string) string { return env[k] }
	if _, err := FromEnv(get); err == nil {
		t.Fatal("missing collector accepted")
	}
	env["OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"] = "https://collector/v1/traces"
	cfg, err := FromEnv(get)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Boundary == nil || cfg.Boundary.Publisher.ServiceName != "ioc-enforcement-boundary" {
		t.Fatal("boundary producer not configured")
	}
	env["BOUNDARY_HOLD_TIMEOUT"] = "1s"
	env["BOUNDARY_EXPORT_TIMEOUT"] = "1s"
	env["BOUNDARY_DECISION_RESERVE"] = "1s"
	if _, err := FromEnv(get); err == nil {
		t.Fatal("budgets exceed total hold")
	}
}
