// Package sidecar contains the Envoy sidecar's configuration boundary.
package sidecar

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"sigs.k8s.io/yaml"
)

type PluginReference struct {
	SpecPath  string `json:"spec_path"`
	Direction string `json:"direction"`
}

type SidecarSpec struct {
	Mediation *MediationSpec `yaml:"mediation"`
}

type MediationSpec struct {
	Inbound  *DirectionSpec `yaml:"inbound"`
	Outbound *DirectionSpec `yaml:"outbound"`
}

type DirectionSpec struct {
	Routes []Route `yaml:"routes"`
}

type RouteTable struct {
	Direction string
	Routes    []Route
}

type Route struct {
	Path               string `json:"path"`
	MASID              string `json:"mas_id"`
	SourceAgentID      string `json:"source_agent_id"`
	DestinationAgentID string `json:"destination_agent_id"`
	Protocol           string `json:"protocol"`
	ItemKind           string `json:"item_kind"`
	OperatingModel     string `json:"operating_model"`
	SourceURISAN       string `json:"source_uri_san"`
	UpstreamCluster    string `json:"upstream_cluster"`
	AllowInsecureLocal bool   `json:"allow_insecure_local"`
}

// PeerInfo comes from Envoy stream/TLS state, never from HTTP headers.
type PeerInfo struct {
	CertificateValidated bool
	URISANs              []string
	UpstreamCluster      string
}

func (r Route) ValidatePeer(peer PeerInfo) error {
	if r.UpstreamCluster == "" || peer.UpstreamCluster != r.UpstreamCluster {
		return fmt.Errorf("sidecar: routed upstream does not match configured destination")
	}
	if r.AllowInsecureLocal {
		return nil
	}
	if !peer.CertificateValidated || r.SourceURISAN == "" {
		return fmt.Errorf("sidecar: authenticated downstream identity is required")
	}
	for _, san := range peer.URISANs {
		if san == r.SourceURISAN {
			return nil
		}
	}
	return fmt.Errorf("sidecar: authenticated downstream does not match configured source")
}

// metadata resolves a route to the mediation core's item metadata. Transport is
// fixed rather than configured: this adapter is the Envoy HTTP filter and only
// ever mediates HTTP, so the ioc.transport discriminator ADR 0031 requires on
// every submit is a property of the adapter, not of the deployment's route table.
func (r Route) metadata() mediation.Metadata {
	return mediation.Metadata{MASID: r.MASID, SourceAgentID: r.SourceAgentID, DestinationAgentID: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Path, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, Transport: cf.TransportHTTP}
}

func ParsePluginReference(raw []byte) (PluginReference, error) {
	var cfg PluginReference
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return PluginReference{}, fmt.Errorf("sidecar config: parse JSON: %w", err)
	}
	if strings.TrimSpace(cfg.SpecPath) == "" {
		return PluginReference{}, fmt.Errorf("sidecar config: spec_path is required")
	}
	if cfg.Direction != "inbound" && cfg.Direction != "outbound" {
		return PluginReference{}, fmt.Errorf("sidecar config: direction must be inbound or outbound")
	}
	return cfg, nil
}

func ReadRouteTable(path, direction string) (RouteTable, error) {
	if direction != "inbound" && direction != "outbound" {
		return RouteTable{}, fmt.Errorf("sidecar config: direction must be inbound or outbound")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return RouteTable{}, fmt.Errorf("sidecar config: read spec %q: %w", path, err)
	}
	var spec SidecarSpec
	if err := yaml.UnmarshalStrict(raw, &spec); err != nil {
		return RouteTable{}, fmt.Errorf("sidecar config: parse spec %q: %w", path, err)
	}
	if spec.Mediation == nil {
		return RouteTable{}, fmt.Errorf("sidecar config: mediation is required")
	}
	selected := spec.Mediation.Inbound
	if direction == "outbound" {
		selected = spec.Mediation.Outbound
	}
	if selected == nil || selected.Routes == nil {
		return RouteTable{}, fmt.Errorf("sidecar config: %s routes are required", direction)
	}
	table := RouteTable{Direction: direction, Routes: selected.Routes}
	if err := table.validate(); err != nil {
		return RouteTable{}, err
	}
	return table, nil
}

func (c RouteTable) validate() error {
	seen := make(map[string]struct{}, len(c.Routes))
	for _, route := range c.Routes {
		if route.Path == "" || !strings.HasPrefix(route.Path, "/") {
			return fmt.Errorf("sidecar config: route path must be absolute")
		}
		if route.MASID == "" || route.SourceAgentID == "" || route.DestinationAgentID == "" || route.Protocol == "" || route.ItemKind == "" || route.OperatingModel == "" {
			return fmt.Errorf("sidecar config: complete CF and audit metadata is required for %q", route.Path)
		}
		if _, duplicate := seen[route.Path]; duplicate {
			return fmt.Errorf("sidecar config: duplicate route %q", route.Path)
		}
		if route.ItemKind != cf.ItemKindL9Message && route.ItemKind != cf.ItemKindToolCall {
			return fmt.Errorf("sidecar config: item_kind must be l9_message or tool_call for %q", route.Path)
		}
		if strings.TrimSpace(route.UpstreamCluster) == "" || strings.TrimSpace(route.UpstreamCluster) != route.UpstreamCluster {
			return fmt.Errorf("sidecar config: upstream_cluster is required for %q", route.Path)
		}
		if route.AllowInsecureLocal {
			if route.SourceURISAN != "" {
				return fmt.Errorf("sidecar config: source_uri_san and allow_insecure_local are mutually exclusive for %q", route.Path)
			}
		} else {
			u, err := url.Parse(route.SourceURISAN)
			if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(route.SourceURISAN, " \t\r\n") {
				return fmt.Errorf("sidecar config: an absolute source_uri_san is required for %q", route.Path)
			}
		}
		seen[route.Path] = struct{}{}
	}
	return nil
}

func (c RouteTable) Resolve(requestPath string) (mediation.Metadata, bool) {
	route, ok := c.Match(requestPath)
	if ok {
		return route.metadata(), true
	}
	return mediation.Metadata{}, false
}

func (c RouteTable) Match(requestPath string) (Route, bool) {
	path, _, _ := strings.Cut(requestPath, "?")
	for _, route := range c.Routes {
		if route.Path == path {
			return route, true
		}
	}
	return Route{}, false
}

type RuntimeConfig struct {
	CF                             cf.Config
	AuditJournalAddress            string
	AuditJournalQueueCapacity      int
	AuditJournalRPCTimeout         time.Duration
	AuditJournalTLS                JournalTLSConfig
	AuditJournalAllowInsecureLocal bool
	MaxMediatedBodyBytes           int
	Capture                        mediation.CapturePolicy
	FailurePosture                 mediation.FailurePosture
}

// JournalTLSConfig is the sidecar's workload identity and trust material for
// the controller's private audit journal.
type JournalTLSConfig struct {
	CAFile     string
	CertFile   string
	KeyFile    string
	ServerName string
}

func RuntimeConfigFromEnv(getenv func(string) string) (RuntimeConfig, error) {
	address := strings.TrimSpace(getenv("CF_ENFORCEMENT_ADDRESS"))
	if address == "" {
		return RuntimeConfig{}, fmt.Errorf("sidecar config: CF_ENFORCEMENT_ADDRESS is required")
	}
	auditJournalAddress := strings.TrimSpace(getenv("AUDIT_JOURNAL_ADDRESS"))
	if auditJournalAddress == "" {
		return RuntimeConfig{}, fmt.Errorf("sidecar config: AUDIT_JOURNAL_ADDRESS is required")
	}
	journalQueueCapacity := 256
	if raw := strings.TrimSpace(getenv("AUDIT_JOURNAL_QUEUE_CAPACITY")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			return RuntimeConfig{}, fmt.Errorf("sidecar config: AUDIT_JOURNAL_QUEUE_CAPACITY must be a positive integer")
		}
		journalQueueCapacity = value
	}
	journalRPCTimeout := 2 * time.Second
	if raw := strings.TrimSpace(getenv("AUDIT_JOURNAL_RPC_TIMEOUT")); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 {
			return RuntimeConfig{}, fmt.Errorf("sidecar config: AUDIT_JOURNAL_RPC_TIMEOUT must be a positive duration")
		}
		journalRPCTimeout = value
	}
	journalAllowInsecureLocal, err := strconv.ParseBool(defaultValue(getenv("AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL"), "false"))
	if err != nil {
		return RuntimeConfig{}, fmt.Errorf("sidecar config: invalid AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL")
	}
	journalTLS := JournalTLSConfig{
		CAFile:     strings.TrimSpace(getenv("AUDIT_JOURNAL_TLS_CA_FILE")),
		CertFile:   strings.TrimSpace(getenv("AUDIT_JOURNAL_TLS_CERT_FILE")),
		KeyFile:    strings.TrimSpace(getenv("AUDIT_JOURNAL_TLS_KEY_FILE")),
		ServerName: strings.TrimSpace(getenv("AUDIT_JOURNAL_TLS_SERVER_NAME")),
	}
	if !journalAllowInsecureLocal && (journalTLS.CAFile == "" || journalTLS.CertFile == "" || journalTLS.KeyFile == "" || journalTLS.ServerName == "") {
		return RuntimeConfig{}, fmt.Errorf("sidecar config: audit journal mTLS requires AUDIT_JOURNAL_TLS_CA_FILE, AUDIT_JOURNAL_TLS_CERT_FILE, AUDIT_JOURNAL_TLS_KEY_FILE, and AUDIT_JOURNAL_TLS_SERVER_NAME")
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
	posture, err := parseFailurePosture(defaultValue(getenv("ENFORCEMENT_FAILURE_POSTURE"), string(mediation.FailClosed)))
	if err != nil {
		return RuntimeConfig{}, err
	}
	return RuntimeConfig{CF: cf.Config{Address: address, Timeout: timeout, AllowPlaintext: plaintext}, AuditJournalAddress: auditJournalAddress, AuditJournalQueueCapacity: journalQueueCapacity, AuditJournalRPCTimeout: journalRPCTimeout, AuditJournalTLS: journalTLS, AuditJournalAllowInsecureLocal: journalAllowInsecureLocal, MaxMediatedBodyBytes: maxBody, Capture: mediation.CapturePolicy{MaxBytes: maxCapture, Redactors: patterns}, FailurePosture: posture}, nil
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
