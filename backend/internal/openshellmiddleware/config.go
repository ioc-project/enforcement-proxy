// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package openshellmiddleware adapts the public OpenShell middleware contract to
// the shared reference-only enforcement service. It does not proxy traffic.
package openshellmiddleware

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

const Version = "0.1.6"
const Revision = "ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47"
const MaxPlatformBodyBytes = 4 << 20
const Capability = "openshell.supervisor-middleware.contract"

type Config struct {
	GatewayID     string                 `json:"gateway_id"`
	Audience      string                 `json:"audience"`
	PublicKeyFile string                 `json:"public_key_file"`
	Activation    *runtimegate.Reference `json:"activation"`
	Sandboxes     []Sandbox              `json:"sandboxes"`
}

type Sandbox struct {
	// WorkloadRef records controller provenance; JWT authentication selects ID.
	WorkloadRef string  `json:"workload_ref,omitempty"`
	ID          string  `json:"sandbox_id"`
	MASID       string  `json:"mas_id"`
	AgentID     string  `json:"agent_id"`
	Routes      []Route `json:"routes"`
}

type Route struct {
	Scheme             string   `json:"scheme"`
	Host               string   `json:"host"`
	Port               uint32   `json:"port"`
	Method             string   `json:"method"`
	Path               string   `json:"path"`
	DestinationAgentID string   `json:"destination_agent_id"`
	Protocol           string   `json:"protocol"`
	ItemKind           string   `json:"item_kind"`
	ActivityContext    string   `json:"activity_context"`
	JSONRPCMethods     []string `json:"jsonrpc_methods,omitempty"`
	Control            bool     `json:"control,omitempty"`
}

func boundedID(value string) bool {
	return value != "" && len(value) <= 256 && !strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func ReadConfig(r io.Reader) (Config, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 4<<20+1))
	if err != nil || len(raw) > 4<<20 {
		return Config{}, errors.New("middleware configuration exceeds limit")
	}
	if _, err := protocolcontext.Object(raw); err != nil {
		return Config{}, errors.New("invalid middleware configuration JSON")
	}
	var c Config
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return Config{}, err
	}
	return c, c.Validate()
}

func (c Config) Validate() error {
	if !boundedID(c.GatewayID) || !boundedID(c.Audience) || !filepath.IsAbs(c.PublicKeyFile) || filepath.Clean(c.PublicKeyFile) != c.PublicKeyFile || c.Activation == nil {
		return errors.New("middleware requires gateway trust and activation")
	}
	// An empty registry permits authenticated discovery while the gateway is
	// provisioning. Every evaluation still rejects an unknown sandbox.
	seen := map[string]bool{}
	for _, s := range c.Sandboxes {
		if !boundedID(s.ID) || !boundedID(s.MASID) || !boundedID(s.AgentID) || seen[s.ID] {
			return errors.New("invalid or duplicate bound sandbox")
		}
		seen[s.ID] = true
		routes := map[string]bool{}
		for _, r := range s.Routes {
			if (r.Scheme != "https" && r.Scheme != "http") || r.Host == "" || len(r.Host) > 253 || strings.ToLower(r.Host) != r.Host || strings.ContainsAny(r.Host, "/*?#@ []\\") || strings.ContainsFunc(r.Host, unicode.IsControl) || r.Port == 0 || r.Port > 65535 || !boundedID(r.Method) || r.Method != strings.ToUpper(r.Method) || len(r.Path) > 8192 || !strings.HasPrefix(r.Path, "/") || strings.ContainsAny(r.Path, "?#") || strings.ContainsFunc(r.Path, unicode.IsControl) || !boundedID(r.DestinationAgentID) {
				return errors.New("route requires an exact HTTP target and canonical destination")
			}
			if r.ActivityContext != "http" && r.ActivityContext != "a2a_observe" && r.ActivityContext != "mcp_observe" {
				return errors.New("unsupported activity context")
			}
			if r.Protocol != "a2a" && r.Protocol != "mcp" && r.Protocol != "llm" {
				return errors.New("unsupported middleware protocol")
			}
			if r.ItemKind != "l9_message" && r.ItemKind != "tool_call" {
				return errors.New("unsupported middleware item kind")
			}
			if (r.Protocol == "mcp" && (r.ItemKind != "tool_call" || r.ActivityContext != "mcp_observe")) || (r.Protocol == "a2a" && (r.ItemKind != "l9_message" || r.ActivityContext != "a2a_observe")) || (r.Protocol == "llm" && (r.ItemKind != "l9_message" || r.ActivityContext != "http")) {
				return errors.New("protocol, item kind and activity context must agree")
			}
			if r.Control && (r.Protocol != "mcp" || !((r.Method == "POST" && len(r.JSONRPCMethods) > 0) || ((r.Method == "GET" || r.Method == "DELETE") && len(r.JSONRPCMethods) == 0))) {
				return errors.New("only enumerated MCP discovery or stream/session control may bypass CF")
			}
			if r.Protocol == "mcp" && !r.Control && (r.Method != "POST" || len(r.JSONRPCMethods) == 0) {
				return errors.New("MCP business routes require explicit tools/call selection")
			}
			methods := r.JSONRPCMethods
			base := r.Scheme + "://" + net.JoinHostPort(r.Host, stringPort(r.Port)) + "/" + r.Method + r.Path + "|"
			if len(methods) == 0 {
				for key := range routes {
					if strings.HasPrefix(key, base) {
						return errors.New("ambiguous middleware route")
					}
				}
				methods = []string{""}
			}
			for _, method := range methods {
				if (r.Control && r.Method == "POST" && method != "server/discover" && method != "initialize" && method != "notifications/initialized" && method != "tools/list" && method != "ping") || (!r.Control && r.Protocol == "mcp" && method != "tools/call") {
					return errors.New("unsupported MCP method selection")
				}
				key := base + method
				if routes[key] || routes[base] {
					return errors.New("ambiguous middleware route")
				}
				routes[key] = true
			}
		}
	}
	return nil
}
