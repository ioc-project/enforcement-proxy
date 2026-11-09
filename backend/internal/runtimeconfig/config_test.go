// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimeconfig

import (
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"strconv"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
)

func TestRuntimeConfigRequiresExplicitLimitsAndRedactors(t *testing.T) {
	base := map[string]string{
		"CF_ENFORCEMENT_ADDRESS":        "cf.example:443",
		"AUDIT_JOURNAL_ADDRESS":         "mediation-core:8081",
		"MAX_MEDIATED_BODY_BYTES":       "1024",
		"AUDIT_CAPTURE_MAX_BYTES":       "512",
		"AUDIT_REDACT_PATTERNS":         `["secret=[^&]+"]`,
		"AUDIT_JOURNAL_TLS_CA_FILE":     "/certs/ca.pem",
		"AUDIT_JOURNAL_TLS_CERT_FILE":   "/certs/sidecar.pem",
		"AUDIT_JOURNAL_TLS_KEY_FILE":    "/certs/sidecar.key",
		"AUDIT_JOURNAL_TLS_SERVER_NAME": "journal.internal",
	}
	getenv := func(key string) string { return base[key] }
	cfg, err := FromEnv(getenv)
	if err != nil || cfg.MaxMediatedBodyBytes != 1024 || cfg.Capture.MaxBytes != 512 || cfg.CF.Address != "cf.example:443" || cfg.AuditJournalAddress != "mediation-core:8081" {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
	delete(base, "AUDIT_REDACT_PATTERNS")
	if _, err := FromEnv(getenv); err == nil {
		t.Fatal("expected missing redactors to fail")
	}
	base["AUDIT_REDACT_PATTERNS"] = "[]"
	if _, err := FromEnv(getenv); err != nil {
		t.Fatalf("expected empty pattern array to succeed: %v", err)
	}
	if cfg.FailurePosture != mediation.FailClosed {
		t.Fatalf("default posture=%q", cfg.FailurePosture)
	}
	if cfg.AuditJournalQueueCapacity != 256 || cfg.AuditJournalRPCTimeout != 2*time.Second {
		t.Fatalf("journal defaults: capacity=%d timeout=%s", cfg.AuditJournalQueueCapacity, cfg.AuditJournalRPCTimeout)
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	cfg, err = FromEnv(getenv)
	if err != nil || cfg.FailurePosture != mediation.FailOpen {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "unknown"
	if _, err := FromEnv(getenv); err == nil {
		t.Fatal("expected invalid failure posture to fail")
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "fail_closed"
	base["AUDIT_JOURNAL_QUEUE_CAPACITY"] = "0"
	if _, err := FromEnv(getenv); err == nil {
		t.Fatal("expected invalid journal capacity to fail")
	}
	base["AUDIT_JOURNAL_QUEUE_CAPACITY"] = "32"
	base["AUDIT_JOURNAL_RPC_TIMEOUT"] = "0s"
	if _, err := FromEnv(getenv); err == nil {
		t.Fatal("expected invalid journal RPC timeout to fail")
	}
}

func TestRuntimeConfigRequiresAuditJournalMTLSUnlessExplicitLocalDevelopmentMode(t *testing.T) {
	base := map[string]string{
		"CF_ENFORCEMENT_ADDRESS":  "cf.example:443",
		"AUDIT_JOURNAL_ADDRESS":   "mediation-core:8081",
		"MAX_MEDIATED_BODY_BYTES": "1024",
		"AUDIT_CAPTURE_MAX_BYTES": "512",
		"AUDIT_REDACT_PATTERNS":   "[]",
	}
	getenv := func(key string) string { return base[key] }
	if _, err := FromEnv(getenv); err == nil {
		t.Fatal("expected missing mTLS configuration to fail")
	}
	base["AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL"] = "true"
	cfg, err := FromEnv(getenv)
	if err != nil || !cfg.AuditJournalAllowInsecureLocal {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
}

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

func TestCaptureCannotExceedPublishedCFNBound(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:9003", "AUDIT_JOURNAL_ADDRESS": "journal:8081", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true", "MAX_MEDIATED_BODY_BYTES": "2097152", "AUDIT_REDACT_PATTERNS": "[]"}
	env["AUDIT_CAPTURE_MAX_BYTES"] = strconv.Itoa(cf.MaxAuditCaptureBytes)
	if _, err := FromEnv(func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	env["AUDIT_CAPTURE_MAX_BYTES"] = strconv.Itoa(cf.MaxAuditCaptureBytes + 1)
	if _, err := FromEnv(func(k string) string { return env[k] }); err == nil {
		t.Fatal("capture configuration can exceed CFN limit")
	}
}
