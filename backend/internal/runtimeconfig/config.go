// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package runtimeconfig loads settings shared by enforcement runtimes.
package runtimeconfig

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type Config struct {
	CF                   cf.Config
	AuditQueueCapacity   int
	AuditRPCTimeout      time.Duration
	MaxMediatedBodyBytes int
	Capture              mediation.CapturePolicy
	FailurePosture       mediation.FailurePosture
	Boundary             *Boundary
}

func FromEnv(getenv func(string) string) (Config, error) {
	boundary, err := boundaryConfig(getenv)
	if err != nil {
		return Config{}, err
	}
	address := strings.TrimSpace(getenv("CF_ENFORCEMENT_ADDRESS"))
	if address == "" {
		return Config{}, fmt.Errorf("sidecar config: CF_ENFORCEMENT_ADDRESS is required")
	}
	auditQueueCapacity := 256
	if raw := strings.TrimSpace(getenv("AUDIT_QUEUE_CAPACITY")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			return Config{}, fmt.Errorf("sidecar config: AUDIT_QUEUE_CAPACITY must be a positive integer")
		}
		auditQueueCapacity = value
	}
	auditRPCTimeout := 2 * time.Second
	if raw := strings.TrimSpace(getenv("AUDIT_RPC_TIMEOUT")); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 {
			return Config{}, fmt.Errorf("sidecar config: AUDIT_RPC_TIMEOUT must be a positive duration")
		}
		auditRPCTimeout = value
	}
	maxBody, err := requiredPositiveInt(getenv, "MAX_MEDIATED_BODY_BYTES")
	if err != nil {
		return Config{}, err
	}
	maxCapture, err := requiredPositiveInt(getenv, "AUDIT_CAPTURE_MAX_BYTES")
	if err != nil {
		return Config{}, err
	}
	patterns, err := parseRedactors(getenv("AUDIT_REDACT_PATTERNS"))
	if err != nil {
		return Config{}, err
	}
	cfConfig, err := cf.ConfigFromEnv(getenv)
	if err != nil {
		return Config{}, fmt.Errorf("sidecar config: %w", err)
	}
	if maxCapture > cf.MaxAuditCaptureBytes {
		return Config{}, fmt.Errorf("sidecar config: AUDIT_CAPTURE_MAX_BYTES exceeds the CF capture limit")
	}
	posture, err := parseFailurePosture(defaultValue(getenv("ENFORCEMENT_FAILURE_POSTURE"), string(mediation.FailClosed)))
	if err != nil {
		return Config{}, err
	}
	return Config{CF: cfConfig, AuditQueueCapacity: auditQueueCapacity, AuditRPCTimeout: auditRPCTimeout, MaxMediatedBodyBytes: maxBody, Capture: mediation.CapturePolicy{MaxBytes: maxCapture, Redactors: patterns}, FailurePosture: posture, Boundary: boundary}, nil
}

func parseFailurePosture(raw string) (mediation.FailurePosture, error) {
	switch mediation.FailurePosture(strings.TrimSpace(raw)) {
	case mediation.FailClosed:
		return mediation.FailClosed, nil
	case mediation.FailOpen:
		return mediation.FailOpen, nil
	default:
		return "", fmt.Errorf("sidecar config: ENFORCEMENT_FAILURE_POSTURE must be fail_closed or fail_open")
	}
}

func requiredPositiveInt(getenv func(string) string, key string) (int, error) {
	raw := strings.TrimSpace(getenv(key))
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("sidecar config: %s must be a positive integer", key)
	}
	return n, nil
}

func parseRedactors(raw string) ([]*regexp.Regexp, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("sidecar config: AUDIT_REDACT_PATTERNS is required; use [] for no patterns")
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, fmt.Errorf("sidecar config: AUDIT_REDACT_PATTERNS must be a JSON array: %w", err)
	}
	patterns := make([]*regexp.Regexp, 0, len(values))
	for _, value := range values {
		pattern, err := regexp.Compile(value)
		if err != nil {
			return nil, fmt.Errorf("sidecar config: invalid audit redaction regex: %w", err)
		}
		patterns = append(patterns, pattern)
	}
	return patterns, nil
}

func defaultValue(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
