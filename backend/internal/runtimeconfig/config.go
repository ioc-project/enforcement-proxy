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

const (
	EnvA2AResponseEnabled = "A2A_RESPONSE_ENABLED"
	EnvMCPResponseEnabled = "MCP_RESPONSE_ENABLED"
)

type Config struct {
	A2AResponseEnabled    bool
	MCPResponseEnabled    bool
	ResponseHoldTimeout   time.Duration
	ResponseMaxConcurrent int
	CF                    cf.Config
	AuditQueueCapacity    int
	AuditRPCTimeout       time.Duration
	MaxMediatedBodyBytes  int
	Capture               mediation.CapturePolicy
	FailurePosture        mediation.FailurePosture
}

func FromEnv(getenv func(string) string) (Config, error) {
	a2aResponseEnabled, err := strconv.ParseBool(defaultValue(getenv(EnvA2AResponseEnabled), "false"))
	if err != nil {
		return Config{}, fmt.Errorf("invalid %s", EnvA2AResponseEnabled)
	}
	mcpResponseEnabled, err := strconv.ParseBool(defaultValue(getenv(EnvMCPResponseEnabled), "false"))
	if err != nil {
		return Config{}, fmt.Errorf("invalid %s", EnvMCPResponseEnabled)
	}
	responseHold, responseConcurrent := 5*time.Second, 32
	if a2aResponseEnabled || mcpResponseEnabled {
		responseHold, err = time.ParseDuration(defaultValue(getenv("A2A_RESPONSE_HOLD_TIMEOUT"), "5s"))
		if err != nil || responseHold <= 0 {
			return Config{}, fmt.Errorf("A2A_RESPONSE_HOLD_TIMEOUT must be positive")
		}
		responseConcurrent, err = strconv.Atoi(defaultValue(getenv("A2A_RESPONSE_MAX_CONCURRENT"), "32"))
		if err != nil || responseConcurrent <= 0 {
			return Config{}, fmt.Errorf("A2A_RESPONSE_MAX_CONCURRENT must be positive")
		}
	}
	connection, err := ConnectionFromEnv(getenv)
	if err != nil {
		return Config{}, fmt.Errorf("sidecar config: %w", err)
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
	if maxCapture > cf.MaxAuditCaptureBytes {
		return Config{}, fmt.Errorf("sidecar config: AUDIT_CAPTURE_MAX_BYTES exceeds the CF capture limit")
	}
	posture, err := parseFailurePosture(defaultValue(getenv("ENFORCEMENT_FAILURE_POSTURE"), string(mediation.FailClosed)))
	if err != nil {
		return Config{}, err
	}
	return Config{A2AResponseEnabled: a2aResponseEnabled, MCPResponseEnabled: mcpResponseEnabled, ResponseHoldTimeout: responseHold, ResponseMaxConcurrent: responseConcurrent, CF: connection.CF, AuditQueueCapacity: connection.AuditQueueCapacity, AuditRPCTimeout: connection.AuditRPCTimeout, MaxMediatedBodyBytes: maxBody, Capture: mediation.CapturePolicy{MaxBytes: maxCapture, Redactors: patterns}, FailurePosture: posture}, nil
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
