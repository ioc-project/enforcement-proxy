// Package runtimeconfig loads settings shared by enforcement runtimes.
package runtimeconfig

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type Config struct {
	CF                             cf.Config
	AuditJournalAddress            string
	AuditJournalQueueCapacity      int
	AuditJournalRPCTimeout         time.Duration
	AuditJournalTLS                auditmtls.ClientConfig
	AuditJournalAllowInsecureLocal bool
	MaxMediatedBodyBytes           int
	Capture                        mediation.CapturePolicy
	FailurePosture                 mediation.FailurePosture
	Boundary                       *Boundary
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
	auditJournalAddress := strings.TrimSpace(getenv("AUDIT_JOURNAL_ADDRESS"))
	if auditJournalAddress == "" {
		return Config{}, fmt.Errorf("sidecar config: AUDIT_JOURNAL_ADDRESS is required")
	}
	journalQueueCapacity := 256
	if raw := strings.TrimSpace(getenv("AUDIT_JOURNAL_QUEUE_CAPACITY")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			return Config{}, fmt.Errorf("sidecar config: AUDIT_JOURNAL_QUEUE_CAPACITY must be a positive integer")
		}
		journalQueueCapacity = value
	}
	journalRPCTimeout := 2 * time.Second
	if raw := strings.TrimSpace(getenv("AUDIT_JOURNAL_RPC_TIMEOUT")); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 {
			return Config{}, fmt.Errorf("sidecar config: AUDIT_JOURNAL_RPC_TIMEOUT must be a positive duration")
		}
		journalRPCTimeout = value
	}
	journalAllowInsecureLocal, err := strconv.ParseBool(defaultValue(getenv("AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL"), "false"))
	if err != nil {
		return Config{}, fmt.Errorf("sidecar config: invalid AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL")
	}
	journalTLS := auditmtls.ClientConfig{
		CAFile:     strings.TrimSpace(getenv("AUDIT_JOURNAL_TLS_CA_FILE")),
		CertFile:   strings.TrimSpace(getenv("AUDIT_JOURNAL_TLS_CERT_FILE")),
		KeyFile:    strings.TrimSpace(getenv("AUDIT_JOURNAL_TLS_KEY_FILE")),
		ServerName: strings.TrimSpace(getenv("AUDIT_JOURNAL_TLS_SERVER_NAME")),
	}
	if !journalAllowInsecureLocal && (journalTLS.CAFile == "" || journalTLS.CertFile == "" || journalTLS.KeyFile == "" || journalTLS.ServerName == "") {
		return Config{}, fmt.Errorf("sidecar config: audit journal mTLS requires AUDIT_JOURNAL_TLS_CA_FILE, AUDIT_JOURNAL_TLS_CERT_FILE, AUDIT_JOURNAL_TLS_KEY_FILE, and AUDIT_JOURNAL_TLS_SERVER_NAME")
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
	timeout := 2 * time.Second
	if raw := strings.TrimSpace(getenv("CF_ENFORCEMENT_TIMEOUT")); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil || timeout <= 0 {
			return Config{}, fmt.Errorf("sidecar config: invalid CF_ENFORCEMENT_TIMEOUT")
		}
	}
	plaintext, err := strconv.ParseBool(defaultValue(getenv("CF_ENFORCEMENT_ALLOW_PLAINTEXT"), "false"))
	if err != nil {
		return Config{}, fmt.Errorf("sidecar config: invalid CF_ENFORCEMENT_ALLOW_PLAINTEXT")
	}
	posture, err := parseFailurePosture(defaultValue(getenv("ENFORCEMENT_FAILURE_POSTURE"), string(mediation.FailClosed)))
	if err != nil {
		return Config{}, err
	}
	return Config{CF: cf.Config{Address: address, Timeout: timeout, AllowPlaintext: plaintext}, AuditJournalAddress: auditJournalAddress, AuditJournalQueueCapacity: journalQueueCapacity, AuditJournalRPCTimeout: journalRPCTimeout, AuditJournalTLS: journalTLS, AuditJournalAllowInsecureLocal: journalAllowInsecureLocal, MaxMediatedBodyBytes: maxBody, Capture: mediation.CapturePolicy{MaxBytes: maxCapture, Redactors: patterns}, FailurePosture: posture, Boundary: boundary}, nil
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
