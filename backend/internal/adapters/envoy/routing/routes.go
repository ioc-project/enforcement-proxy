// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package routing owns Envoy routes and their peer bindings.
package routing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type PluginReference struct {
	SpecSHA256           string                        `json:"spec_sha256"`
	ActivationKubernetes *runtimegate.KubernetesConfig `json:"activation_kubernetes,omitempty"`
	ActiveSpanBridge     bool                          `json:"active_span_bridge,omitempty"`
	LocalWorkloadBinding bool                          `json:"local_workload_binding,omitempty"`
	SpecPath             string                        `json:"spec_path"`
	Direction            string                        `json:"direction"`
	ActivationFile       string                        `json:"activation_file,omitempty"`
	ActivationEpoch      string                        `json:"activation_epoch,omitempty"`
	ActivationGeneration string                        `json:"activation_generation,omitempty"`
}

func ParsePluginReference(raw []byte) (PluginReference, error) {
	var cfg PluginReference
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return PluginReference{}, fmt.Errorf("sidecar config: parse JSON: %w", err)
	}
	digestBytes, digestErr := hex.DecodeString(cfg.SpecSHA256)
	if digestErr != nil || len(digestBytes) != 32 || cfg.SpecSHA256 != strings.ToLower(cfg.SpecSHA256) {
		return PluginReference{}, fmt.Errorf("sidecar config: exact spec_sha256 is required")
	}
	if strings.TrimSpace(cfg.SpecPath) == "" {
		return PluginReference{}, fmt.Errorf("sidecar config: spec_path is required")
	}
	if cfg.Direction != "inbound" && cfg.Direction != "outbound" {
		return PluginReference{}, fmt.Errorf("sidecar config: direction must be inbound or outbound")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return PluginReference{}, fmt.Errorf("sidecar config: invalid plugin object")
	}
	if cfg.ActivationKubernetes == nil && cfg.ActivationFile == "" {
		return PluginReference{}, fmt.Errorf("sidecar config: controller-owned activation source is required")
	}
	_, fileSet := fields["activation_file"]
	_, epochSet := fields["activation_epoch"]
	_, generationSet := fields["activation_generation"]
	if cfg.ActivationKubernetes != nil && (fileSet || epochSet || generationSet) {
		return PluginReference{}, fmt.Errorf("sidecar config: activation must select one control source")
	}
	if fileSet || epochSet || generationSet {
		if !filepath.IsAbs(cfg.ActivationFile) || strings.ContainsRune(cfg.ActivationFile, 0) || strings.TrimSpace(cfg.ActivationEpoch) == "" || strings.TrimSpace(cfg.ActivationGeneration) == "" {
			return PluginReference{}, fmt.Errorf("sidecar config: activation requires an absolute file path, epoch and generation")
		}
	}
	return cfg, nil
}

type SidecarSpec struct {
	Mediation *MediationSpec `yaml:"mediation"`
}

type MediationSpec struct {
	Inbound  *DirectionSpec `yaml:"inbound"`
	Outbound *DirectionSpec `yaml:"outbound"`
}

type DirectionSpec struct {
	Routes          []Route        `json:"routes" yaml:"routes"`
	UnmatchedAction string         `json:"unmatched_action,omitempty" yaml:"unmatched_action,omitempty"`
	ControlRoutes   []ControlRoute `json:"control_routes,omitempty" yaml:"control_routes,omitempty"`
}

// ControlRoute grants an exact per-profile operational capability. It deliberately
// carries no business identity or activation lease, so startup probes can run
// before business readiness. Its destination is always native Envoy stream state.
type ControlRoute struct {
	Method          string `json:"method" yaml:"method"`
	Path            string `json:"path" yaml:"path"`
	UpstreamCluster string `json:"upstream_cluster" yaml:"upstream_cluster"`
	SourceURISAN    string `json:"source_uri_san,omitempty" yaml:"source_uri_san,omitempty"`
}

func ReadRouteTable(path, direction string) (RouteTable, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return RouteTable{}, fmt.Errorf("sidecar config: read spec: %w", err)
	}
	return parseRouteTable(raw, direction)
}

// ReadBoundRouteTable verifies and decodes the same immutable bytes. A delayed
// projected volume cannot load a different generation under an active lease.
func ReadBoundRouteTable(path, direction, digest string) (RouteTable, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return RouteTable{}, fmt.Errorf("sidecar config: protected spec is unavailable")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != digest {
		return RouteTable{}, fmt.Errorf("sidecar config: protected spec digest differs from the active generation")
	}
	return parseRouteTable(raw, direction)
}

func parseRouteTable(raw []byte, direction string) (RouteTable, error) {
	if direction != "inbound" && direction != "outbound" {
		return RouteTable{}, fmt.Errorf("sidecar config: direction must be inbound or outbound")
	}
	var spec SidecarSpec
	if err := yaml.UnmarshalStrict(raw, &spec); err != nil {
		return RouteTable{}, fmt.Errorf("sidecar config: parse spec: %w", err)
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
	table := RouteTable{Direction: direction, Routes: selected.Routes, UnmatchedAction: selected.UnmatchedAction, ControlRoutes: selected.ControlRoutes}
	if err := table.validate(); err != nil {
		return RouteTable{}, err
	}
	return table, nil
}

type RouteTable struct {
	Direction       string
	Routes          []Route
	UnmatchedAction string         `json:"unmatched_action,omitempty" yaml:"unmatched_action,omitempty"`
	ControlRoutes   []ControlRoute `json:"control_routes,omitempty" yaml:"control_routes,omitempty"`
}

type Route struct {
	SourceMode            string            `json:"source_mode,omitempty"`
	LocalWorkload         *WorkloadIdentity `json:"local_workload,omitempty"`
	Path                  string            `json:"path"`
	MASID                 string            `json:"mas_id"`
	SourceAgentID         string            `json:"source_agent_id"`
	DestinationAgentID    string            `json:"destination_agent_id"`
	Protocol              string            `json:"protocol"`
	ItemKind              string            `json:"item_kind"`
	OperatingModel        string            `json:"operating_model"`
	SourceURISAN          string            `json:"source_uri_san"`
	UpstreamCluster       string            `json:"upstream_cluster"`
	AllowInsecureLocal    bool              `json:"allow_insecure_local"`
	ActivityProfile       string            `json:"activity_profile"`
	JSONRPCMethods        []string          `json:"jsonrpc_methods,omitempty"`
	JSONRPCControlMethods []string          `json:"jsonrpc_control_methods,omitempty" yaml:"jsonrpc_control_methods,omitempty"`
	ControlHTTPMethods    []string          `json:"control_http_methods,omitempty" yaml:"control_http_methods,omitempty"`
	// Empty retains legacy HTTP generation. Explicit modes require native context.
	ActivityContext string `json:"activity_context,omitempty"`
}

// metadata resolves a route to the mediation core's item metadata. Transport is
// fixed rather than configured: this adapter is the Envoy HTTP filter and only
// ever mediates HTTP, so the ioc.transport discriminator ADR 0031 requires on
// every submit is a property of the adapter, not of the deployment's route table.
func (r Route) Metadata() mediation.Metadata {
	return mediation.Metadata{MASID: r.MASID, SourceAgentID: r.SourceAgentID, DestinationAgentID: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Path, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, Transport: cf.TransportHTTP}
}

func (c RouteTable) Resolve(requestPath string) (mediation.Metadata, bool) {
	route, ok := c.Match(requestPath)
	if ok {
		return route.Metadata(), true
	}
	return mediation.Metadata{}, false
}

func (c RouteTable) Match(requestPath string, nativeCluster ...string) (Route, bool) {
	path, _, _ := strings.Cut(requestPath, "?")
	var fallback *Route
	for _, route := range c.Routes {
		if route.Path == path {
			if len(nativeCluster) == 0 || route.UpstreamCluster == nativeCluster[0] {
				return route, true
			}
			if fallback == nil {
				copy := route
				fallback = &copy
			}
		}
	}
	// Preserve fail-closed handling for a governed path with an unknown cluster.
	if fallback != nil {
		return *fallback, true
	}
	return Route{}, false
}

// HasClusterVariants avoids another native peer read for ordinary single routes.
func (c RouteTable) HasClusterVariants(requestPath string) bool {
	path, _, _ := strings.Cut(requestPath, "?")
	count := 0
	for _, route := range c.Routes {
		if route.Path == path {
			count++
		}
	}
	return count > 1
}

// PeerInfo comes from Envoy stream/TLS state, never from HTTP headers.
type PeerInfo struct {
	PhysicalRemoteAddress string
	LocalWorkload         *WorkloadIdentity
	CertificateValidated  bool
	URISANs               []string
	UpstreamCluster       string
}

func (r Route) ValidatePeer(peer PeerInfo) error {
	if r.UpstreamCluster == "" || peer.UpstreamCluster != r.UpstreamCluster {
		return fmt.Errorf("sidecar: routed upstream does not match configured destination")
	}
	if r.SourceMode == "istio_local_workload" {
		if r.LocalWorkload == nil || peer.LocalWorkload == nil || *r.LocalWorkload != *peer.LocalWorkload {
			return fmt.Errorf("sidecar: protected local workload identity is required")
		}
		return nil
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

// MatchPeer selects canonical inbound metadata from the verified mesh caller.
// Unknown callers retain a configured route so the later peer check denies;
// absence of a valid SAN must never turn a protected path into a bypass.
func (c RouteTable) MatchPeer(requestPath string, peer PeerInfo) (Route, bool) {
	path, _, _ := strings.Cut(requestPath, "?")
	var first Route
	found := false
	for _, route := range c.Routes {
		if route.Path != path {
			continue
		}
		if !found {
			first = route
			found = true
		}
		if route.ValidatePeer(peer) == nil {
			return route, true
		}
	}
	return first, found
}

func (c RouteTable) validate() error {
	switch c.UnmatchedAction {
	case "", "passthrough", "deny":
	default:
		return fmt.Errorf("sidecar config: unmatched_action must be passthrough or deny")
	}
	seenControls := make(map[ControlRoute]bool, len(c.ControlRoutes))
	for _, control := range c.ControlRoutes {
		if control.SourceURISAN != "" && !absoluteSourceSAN(control.SourceURISAN) {
			return fmt.Errorf("sidecar config: operational control source_uri_san must be absolute")
		}
		if !exactHTTPMethod(control.Method) || !exactControlPath(control.Path) || !exactControlCluster(control.UpstreamCluster) || seenControls[control] {
			return fmt.Errorf("sidecar config: invalid or duplicate operational control route")
		}
		for _, route := range c.Routes {
			path, _, _ := strings.Cut(route.Path, "?")
			if control.Path == path {
				return fmt.Errorf("sidecar config: operational control cannot shadow a business route")
			}
		}
		seenControls[control] = true
	}
	seen := make(map[string]Route, len(c.Routes))
	clusters := make(map[string]bool, len(c.Routes))
	peers := make(map[string]bool, len(c.Routes))
	for _, route := range c.Routes {
		switch route.ActivityContext {
		case "", "http":
		case "a2a_observe":
			if route.Protocol != "a2a" {
				return fmt.Errorf("sidecar config: a2a_observe requires an A2A route")
			}
		case "mcp_observe":
			if route.Protocol != "mcp" {
				return fmt.Errorf("sidecar config: mcp_observe requires an MCP route")
			}
		default:
			return fmt.Errorf("sidecar config: unknown activity_context")
		}
		// LLM requests carry no body context. An empty mode would generate a trace
		// that never matches the SDK's llm.* events, so require the HTTP carrier.
		if route.Protocol == "llm" && route.ActivityContext != "http" {
			return fmt.Errorf("sidecar config: llm routes require activity_context http")
		}
		if route.Path == "" || !strings.HasPrefix(route.Path, "/") {
			return fmt.Errorf("sidecar config: route path must be absolute")
		}
		if route.MASID == "" || route.SourceAgentID == "" || route.DestinationAgentID == "" || route.Protocol == "" || route.ItemKind == "" || route.OperatingModel == "" {
			return fmt.Errorf("sidecar config: complete CF and audit metadata is required for %q", route.Path)
		}
		if previous, duplicate := seen[route.Path]; duplicate {
			outboundVariant := c.Direction == "outbound" && previous.SourceMode == "istio_local_workload" && route.SourceMode == "istio_local_workload" && !clusters[route.Path+"\x00"+route.UpstreamCluster]
			inboundVariant := c.Direction == "inbound" && !previous.AllowInsecureLocal && !route.AllowInsecureLocal && previous.SourceURISAN != "" && route.SourceURISAN != "" && !peers[route.Path+"\x00"+route.UpstreamCluster+"\x00"+route.SourceURISAN]
			if !outboundVariant && !inboundVariant {
				return fmt.Errorf("sidecar config: duplicate route %q", route.Path)
			}
		}
		if route.ItemKind != cf.ItemKindL9Message && route.ItemKind != cf.ItemKindToolCall {
			return fmt.Errorf("sidecar config: item_kind must be l9_message or tool_call for %q", route.Path)
		}
		if route.ActivityProfile != "" && route.ActivityProfile != "external" && route.ActivityProfile != "boundary" {
			return fmt.Errorf("sidecar config: unknown activity_profile for %q", route.Path)
		}
		methods := map[string]bool{}
		for _, method := range route.JSONRPCMethods {
			methods[method] = true
		}
		controlMethods := map[string]bool{}
		for _, method := range route.JSONRPCControlMethods {
			if method == "" || strings.TrimSpace(method) != method || strings.Contains(method, "*") || controlMethods[method] || methods[method] {
				return fmt.Errorf("sidecar config: invalid, duplicate or overlapping JSON-RPC control method")
			}
			controlMethods[method] = true
		}
		httpControls := map[string]bool{}
		for _, method := range route.ControlHTTPMethods {
			// POST must always select an operation from the JSON-RPC envelope.
			if (method != "GET" && method != "DELETE") || httpControls[method] {
				return fmt.Errorf("sidecar config: HTTP controls must be explicit GET or DELETE")
			}
			httpControls[method] = true
		}
		if len(route.JSONRPCMethods) > 0 {
			methods := map[string]bool{}
			for _, method := range route.JSONRPCMethods {
				if method == "" || strings.TrimSpace(method) != method || methods[method] {
					return fmt.Errorf("sidecar config: invalid or duplicate JSON-RPC method")
				}
				methods[method] = true
			}
		}
		if strings.TrimSpace(route.UpstreamCluster) == "" || strings.TrimSpace(route.UpstreamCluster) != route.UpstreamCluster {
			return fmt.Errorf("sidecar config: upstream_cluster is required for %q", route.Path)
		}
		if route.SourceMode != "" && route.SourceMode != "istio_local_workload" {
			return fmt.Errorf("sidecar config: unknown source_mode")
		}
		if route.SourceMode == "istio_local_workload" {
			if c.Direction != "outbound" || route.AllowInsecureLocal || route.SourceURISAN != "" || route.LocalWorkload == nil || !route.LocalWorkload.Valid() || route.LocalWorkload.MASID != route.MASID || route.LocalWorkload.SourceAgentID != route.SourceAgentID {
				return fmt.Errorf("sidecar config: local workload mode requires outbound direction and exclusive complete binding")
			}
			parts := strings.Split(route.UpstreamCluster, "|")
			port := 0
			if len(parts) == 4 {
				port, _ = strconv.Atoi(parts[1])
			}
			if len(parts) != 4 || parts[0] != "outbound" || port < 1 || port > 65535 || parts[3] == "" || strings.ContainsAny(route.UpstreamCluster, "* \t\r\n") {
				return fmt.Errorf("sidecar config: local workload requires exact Istio outbound cluster")
			}
		} else if route.LocalWorkload != nil {
			return fmt.Errorf("sidecar config: local_workload requires explicit source_mode")
		}
		if route.SourceMode == "istio_local_workload" {
			// This source is checked against protected Pod state, not downstream TLS.
		} else if route.AllowInsecureLocal {
			if route.SourceURISAN != "" {
				return fmt.Errorf("sidecar config: source_uri_san and allow_insecure_local are mutually exclusive for %q", route.Path)
			}
		} else {
			u, err := url.Parse(route.SourceURISAN)
			if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(route.SourceURISAN, " \t\r\n") {
				return fmt.Errorf("sidecar config: an absolute source_uri_san is required for %q", route.Path)
			}
		}
		seen[route.Path] = route
		clusters[route.Path+"\x00"+route.UpstreamCluster] = true
		peers[route.Path+"\x00"+route.UpstreamCluster+"\x00"+route.SourceURISAN] = true
	}
	return nil
}

// Validate lets deployment adapters share exactly the data-plane validation.
func (c RouteTable) Validate() error { return c.validate() }

func exactHTTPMethod(method string) bool {
	if method == "" {
		return false
	}
	for _, ch := range method {
		if ch < 'A' || ch > 'Z' {
			return false
		}
	}
	return true
}

func exactControlPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && !strings.ContainsAny(path, "*?# \t\r\n\x00")
}

func exactControlCluster(cluster string) bool {
	return cluster != "" && !strings.ContainsAny(cluster, "*?# \t\r\n\x00")
}

// MatchControl matches the entire HTTP target; query strings are not expanded
// into additional operational capabilities. Business paths take precedence.
func (c RouteTable) MatchControl(method, path, cluster string) bool {
	return c.MatchControlPeer(method, path, PeerInfo{UpstreamCluster: cluster})
}

// MatchControlPeer also enforces an optional native certificate binding. The
// cluster-only matcher deliberately cannot grant a certificate-bound control.
func (c RouteTable) MatchControlPeer(method, path string, peer PeerInfo) bool {
	if _, governed := c.Match(path); governed {
		return false
	}
	for _, control := range c.ControlRoutes {
		if control.Method != method || control.Path != path || control.UpstreamCluster != peer.UpstreamCluster {
			continue
		}
		if control.SourceURISAN == "" {
			return true
		}
		if peer.CertificateValidated {
			for _, san := range peer.URISANs {
				if san == control.SourceURISAN {
					return true
				}
			}
		}
	}
	return false
}

func absoluteSourceSAN(san string) bool {
	u, err := url.Parse(san)
	return err == nil && u.Scheme != "" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(san, " \t\r\n")
}

// ValidateControlPeer permits protocol startup before business activation and
// ready-dependent local identity projection. Any configured certificate binding
// and the resolved native destination remain mandatory. Headers grant no identity.
func (r Route) ValidateControlPeer(peer PeerInfo) error {
	if r.UpstreamCluster == "" || peer.UpstreamCluster != r.UpstreamCluster {
		return fmt.Errorf("sidecar: routed upstream does not match configured destination")
	}
	if r.SourceMode == "istio_local_workload" {
		return nil
	}
	return r.ValidatePeer(peer)
}
