// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimeconfig_test

import (
	runtimeconfig "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"strconv"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
)

func TestRuntimeConfigRequiresExplicitLimitsAndRedactors(t *testing.T) {
	base := map[string]string{
		"CF_ENFORCEMENT_ADDRESS":  "cf.example:443",
		"MAX_MEDIATED_BODY_BYTES": "1024",
		"AUDIT_CAPTURE_MAX_BYTES": "512",
		"AUDIT_REDACT_PATTERNS":   `["secret=[^&]+"]`,
	}
	getenv := func(key string) string { return base[key] }
	cfg, err := runtimeconfig.FromEnv(getenv)
	if err != nil || cfg.MaxMediatedBodyBytes != 1024 || cfg.Capture.MaxBytes != 512 || cfg.CF.Address != "cf.example:443" {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
	delete(base, "AUDIT_REDACT_PATTERNS")
	if _, err := runtimeconfig.FromEnv(getenv); err == nil {
		t.Fatal("expected missing redactors to fail")
	}
	base["AUDIT_REDACT_PATTERNS"] = "[]"
	if _, err := runtimeconfig.FromEnv(getenv); err != nil {
		t.Fatalf("expected empty pattern array to succeed: %v", err)
	}
	if cfg.FailurePosture != mediation.FailClosed {
		t.Fatalf("default posture=%q", cfg.FailurePosture)
	}
	if cfg.AuditQueueCapacity != 256 || cfg.AuditRPCTimeout != 2*time.Second {
		t.Fatalf("delivery defaults: capacity=%d timeout=%s", cfg.AuditQueueCapacity, cfg.AuditRPCTimeout)
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	cfg, err = runtimeconfig.FromEnv(getenv)
	if err != nil || cfg.FailurePosture != mediation.FailOpen {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "unknown"
	if _, err := runtimeconfig.FromEnv(getenv); err == nil {
		t.Fatal("expected invalid failure posture to fail")
	}
	base["ENFORCEMENT_FAILURE_POSTURE"] = "fail_closed"
	base["AUDIT_QUEUE_CAPACITY"] = "0"
	if _, err := runtimeconfig.FromEnv(getenv); err == nil {
		t.Fatal("expected invalid delivery capacity to fail")
	}
	base["AUDIT_QUEUE_CAPACITY"] = "32"
	base["AUDIT_RPC_TIMEOUT"] = "0s"
	if _, err := runtimeconfig.FromEnv(getenv); err == nil {
		t.Fatal("expected invalid delivery RPC timeout to fail")
	}
}

func TestRuntimeConfigUsesCFConnectionForAudit(t *testing.T) {
	base := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf.example:443", "MAX_MEDIATED_BODY_BYTES": "1024", "AUDIT_CAPTURE_MAX_BYTES": "512", "AUDIT_REDACT_PATTERNS": "[]"}
	cfg, err := runtimeconfig.FromEnv(func(key string) string { return base[key] })
	if err != nil || cfg.AuditQueueCapacity != 256 || cfg.AuditRPCTimeout != 2*time.Second {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
}

func TestBoundaryConfigurationRejectsMissingEndpointAndInvalidBudgets(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:443", "MAX_MEDIATED_BODY_BYTES": "100", "AUDIT_CAPTURE_MAX_BYTES": "20", "AUDIT_REDACT_PATTERNS": "[]", "BOUNDARY_ACTIVITY_ENABLED": "true"}
	get := func(k string) string { return env[k] }
	if _, err := runtimeconfig.FromEnv(get); err == nil {
		t.Fatal("missing collector accepted")
	}
	env["OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"] = "https://collector/v1/traces"
	cfg, err := runtimeconfig.FromEnv(get)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Boundary == nil || cfg.Boundary.Publisher.ServiceName != "ioc-enforcement-boundary" {
		t.Fatal("boundary producer not configured")
	}
	env["BOUNDARY_HOLD_TIMEOUT"] = "1s"
	env["BOUNDARY_EXPORT_TIMEOUT"] = "1s"
	env["BOUNDARY_DECISION_RESERVE"] = "1s"
	if _, err := runtimeconfig.FromEnv(get); err == nil {
		t.Fatal("budgets exceed total hold")
	}
}

func TestCaptureCannotExceedPublishedCFNBound(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:9003", "MAX_MEDIATED_BODY_BYTES": "2097152", "AUDIT_REDACT_PATTERNS": "[]"}
	env["AUDIT_CAPTURE_MAX_BYTES"] = strconv.Itoa(cf.MaxAuditCaptureBytes)
	if _, err := runtimeconfig.FromEnv(func(k string) string { return env[k] }); err != nil {
		t.Fatal(err)
	}
	env["AUDIT_CAPTURE_MAX_BYTES"] = strconv.Itoa(cf.MaxAuditCaptureBytes + 1)
	if _, err := runtimeconfig.FromEnv(func(k string) string { return env[k] }); err == nil {
		t.Fatal("capture configuration can exceed CFN limit")
	}
}
