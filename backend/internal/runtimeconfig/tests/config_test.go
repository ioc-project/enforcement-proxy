// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimeconfig_test

import (
	runtimeconfig "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"strconv"
	"strings"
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

func TestA2AResponseGateDoesNotRequirePublisher(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:443", "MAX_MEDIATED_BODY_BYTES": "100", "AUDIT_CAPTURE_MAX_BYTES": "20", "AUDIT_REDACT_PATTERNS": "[]", "A2A_RESPONSE_ENABLED": "true"}
	cfg, err := runtimeconfig.FromEnv(func(k string) string { return env[k] })
	if err != nil || !cfg.A2AResponseEnabled || cfg.Boundary != nil {
		t.Fatalf("reference-only response gate must work without publisher: %+v %v", cfg, err)
	}
}

func TestConnectionSettingsDoNotConsumeCaptureOrBoundaryConfiguration(t *testing.T) {
	env := map[string]string{
		"CF_ENFORCEMENT_ADDRESS":    "cf.example:443",
		"MAX_MEDIATED_BODY_BYTES":   "invalid",
		"AUDIT_CAPTURE_MAX_BYTES":   "invalid",
		"AUDIT_REDACT_PATTERNS":     "invalid",
		"BOUNDARY_ACTIVITY_ENABLED": "true",
	}
	c, err := runtimeconfig.ConnectionFromEnv(func(k string) string { return env[k] })
	if err != nil || c.CF.Address != "cf.example:443" || c.AuditQueueCapacity != 256 || c.AuditRPCTimeout != 2*time.Second {
		t.Fatalf("connection=%+v error=%v", c, err)
	}
	for _, key := range []string{"CF_ENFORCEMENT_ADDRESS", "AUDIT_QUEUE_CAPACITY", "AUDIT_RPC_TIMEOUT"} {
		t.Run(key, func(t *testing.T) {
			invalid := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf.example:443"}
			invalid[key] = ""
			if key != "CF_ENFORCEMENT_ADDRESS" {
				invalid[key] = "0"
			}
			if _, err := runtimeconfig.ConnectionFromEnv(func(k string) string { return invalid[k] }); err == nil {
				t.Fatal("invalid shared setting accepted")
			}
		})
	}
}

func TestConnectionSettingsPreserveOverrides(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:443", "AUDIT_QUEUE_CAPACITY": "17", "AUDIT_RPC_TIMEOUT": "350ms"}
	c, err := runtimeconfig.ConnectionFromEnv(func(k string) string { return env[k] })
	if err != nil || c.AuditQueueCapacity != 17 || c.AuditRPCTimeout != 350*time.Millisecond {
		t.Fatalf("connection=%+v error=%v", c, err)
	}
}

func TestFullLoaderRetainsCaptureRequirementsAndErrorContext(t *testing.T) {
	for _, key := range []string{"MAX_MEDIATED_BODY_BYTES", "AUDIT_CAPTURE_MAX_BYTES", "AUDIT_REDACT_PATTERNS", "CF_ENFORCEMENT_ADDRESS", "AUDIT_QUEUE_CAPACITY", "AUDIT_RPC_TIMEOUT"} {
		t.Run(key, func(t *testing.T) {
			env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:443", "MAX_MEDIATED_BODY_BYTES": "1024", "AUDIT_CAPTURE_MAX_BYTES": "512", "AUDIT_REDACT_PATTERNS": "[]"}
			if key == "AUDIT_QUEUE_CAPACITY" || key == "AUDIT_RPC_TIMEOUT" {
				env[key] = "invalid"
			} else {
				delete(env, key)
			}
			_, err := runtimeconfig.FromEnv(func(k string) string { return env[k] })
			if err == nil || !strings.HasPrefix(err.Error(), "sidecar config:") || !strings.Contains(err.Error(), key) {
				t.Fatalf("missing setting or error context for %s: %v", key, err)
			}
		})
	}
}

func TestResponseBudgetsAreIndependentOfBoundaryPublication(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:443", "MAX_MEDIATED_BODY_BYTES": "100", "AUDIT_CAPTURE_MAX_BYTES": "20", "AUDIT_REDACT_PATTERNS": "[]", "A2A_RESPONSE_ENABLED": "true", "A2A_RESPONSE_HOLD_TIMEOUT": "17s", "A2A_RESPONSE_MAX_CONCURRENT": "3"}
	get := func(k string) string { return env[k] }
	cfg, err := runtimeconfig.FromEnv(get)
	if err != nil || cfg.ResponseHoldTimeout != 17*time.Second || cfg.ResponseMaxConcurrent != 3 || cfg.Boundary != nil {
		t.Fatalf("%+v %v", cfg, err)
	}
	for _, key := range []string{"A2A_RESPONSE_HOLD_TIMEOUT", "A2A_RESPONSE_MAX_CONCURRENT"} {
		old := env[key]
		env[key] = "0"
		if _, err := runtimeconfig.FromEnv(get); err == nil {
			t.Fatalf("invalid %s accepted", key)
		}
		env[key] = old
	}
}
