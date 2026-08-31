// Package sidecar contains the Envoy sidecar's configuration boundary.
package sidecar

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

type PluginConfig struct {
	Direction string  `json:"direction"`
	Routes    []Route `json:"routes"`
}

type Route struct {
	Path               string `json:"path"`
	MASID              string `json:"mas_id"`
	SourceAgentID      string `json:"source_agent_id"`
	DestinationAgentID string `json:"destination_agent_id"`
	Protocol           string `json:"protocol"`
	ItemKind           string `json:"item_kind"`
	OperatingModel     string `json:"operating_model"`
}

func (r Route) metadata() mediation.Metadata {
	return mediation.Metadata{MASID: r.MASID, SourceAgentID: r.SourceAgentID, DestinationAgentID: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Path, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel}
}

func ParsePluginConfig(raw []byte) (PluginConfig, error) {
	var cfg PluginConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return PluginConfig{}, fmt.Errorf("sidecar config: parse JSON: %w", err)
	}
	if cfg.Direction != "inbound" && cfg.Direction != "outbound" {
		return PluginConfig{}, fmt.Errorf("sidecar config: direction must be inbound or outbound")
	}
	if len(cfg.Routes) == 0 {
		return PluginConfig{}, fmt.Errorf("sidecar config: routes are required")
	}
	seen := make(map[string]struct{}, len(cfg.Routes))
	for _, route := range cfg.Routes {
		if route.Path == "" || !strings.HasPrefix(route.Path, "/") {
			return PluginConfig{}, fmt.Errorf("sidecar config: route path must be absolute")
		}
		if route.MASID == "" || route.SourceAgentID == "" || route.DestinationAgentID == "" || route.Protocol == "" || route.ItemKind == "" || route.OperatingModel == "" {
			return PluginConfig{}, fmt.Errorf("sidecar config: complete CF and audit metadata is required for %q", route.Path)
		}
		if _, duplicate := seen[route.Path]; duplicate {
			return PluginConfig{}, fmt.Errorf("sidecar config: duplicate route %q", route.Path)
		}
		seen[route.Path] = struct{}{}
	}
	return cfg, nil
}

func (c PluginConfig) Resolve(requestPath string) (mediation.Metadata, bool) {
	path, _, _ := strings.Cut(requestPath, "?")
	for _, route := range c.Routes {
		if route.Path == path {
			return route.metadata(), true
		}
	}
	return mediation.Metadata{}, false
}

type RuntimeConfig struct {
	CF                   cf.Config
	DSN                  string
	MaxMediatedBodyBytes int
	Capture              mediation.CapturePolicy
}

func RuntimeConfigFromEnv(getenv func(string) string) (RuntimeConfig, error) {
	address := strings.TrimSpace(getenv("CF_ENFORCEMENT_ADDRESS"))
	if address == "" {
		return RuntimeConfig{}, fmt.Errorf("sidecar config: CF_ENFORCEMENT_ADDRESS is required")
	}
	dsn := strings.TrimSpace(getenv("IOC_REQUEST_STORE_DSN"))
	if dsn == "" {
		return RuntimeConfig{}, fmt.Errorf("sidecar config: IOC_REQUEST_STORE_DSN is required")
	}
	maxBody, err := requiredPositiveInt(getenv, "MAX_MEDIATED_BODY_BYTES")
	if err != nil {
		return RuntimeConfig{}, err
	}
	maxCapture, err := requiredPositiveInt(getenv, "AUDIT_CAPTURE_MAX_BYTES")
	if err != nil {
		return RuntimeConfig{}, err
	}
	patterns, err := parseRedactors(getenv("AUDIT_REDACT_PATTERNS"))
	if err != nil {
		return RuntimeConfig{}, err
	}
	timeout := 2 * time.Second
	if raw := strings.TrimSpace(getenv("CF_ENFORCEMENT_TIMEOUT")); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil || timeout <= 0 {
			return RuntimeConfig{}, fmt.Errorf("sidecar config: invalid CF_ENFORCEMENT_TIMEOUT")
		}
	}
	plaintext, err := strconv.ParseBool(defaultValue(getenv("CF_ENFORCEMENT_ALLOW_PLAINTEXT"), "false"))
	if err != nil {
		return RuntimeConfig{}, fmt.Errorf("sidecar config: invalid CF_ENFORCEMENT_ALLOW_PLAINTEXT")
	}
	return RuntimeConfig{CF: cf.Config{Address: address, Timeout: timeout, AllowPlaintext: plaintext}, DSN: dsn, MaxMediatedBodyBytes: maxBody, Capture: mediation.CapturePolicy{MaxBytes: maxCapture, Redactors: patterns}}, nil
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
