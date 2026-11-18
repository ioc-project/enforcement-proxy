// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package routing_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	routing "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/routing"
)

const strictSpecRoute = `{path: /mcp, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: mcp, item_kind: tool_call, operating_model: black-box, upstream_cluster: upstream, source_uri_san: 'spiffe://test/source', jsonrpc_methods: [tools/call], jsonrpc_control_methods: [initialize], control_http_methods: [GET, DELETE]}`

func TestStrictHTTPPolicyRoundTripAndImmutableDigest(t *testing.T) {
	raw := []byte(fmt.Sprintf(`mediation: {inbound: {unmatched_action: deny, control_routes: [{method: GET, path: /health, upstream_cluster: upstream}], routes: [%s]}}`, strictSpecRoute))
	path := writeSidecarSpec(t, string(raw))
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	table, err := routing.ReadBoundRouteTable(path, "inbound", digest)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(table)
	var wire map[string]json.RawMessage
	_ = json.Unmarshal(encoded, &wire)
	if string(wire["unmatched_action"]) != `"deny"` || len(wire["control_routes"]) == 0 {
		t.Fatalf("policy lost: %s", encoded)
	}
	route, _ := json.Marshal(table.Routes[0])
	_ = json.Unmarshal(route, &wire)
	if string(wire["jsonrpc_control_methods"]) != `["initialize"]` || string(wire["control_http_methods"]) != `["GET","DELETE"]` {
		t.Fatalf("route controls lost: %s", route)
	}
	changed := []byte(fmt.Sprintf(`mediation: {inbound: {unmatched_action: passthrough, routes: [%s]}}`, strictSpecRoute))
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := routing.ReadBoundRouteTable(path, "inbound", digest); err == nil {
		t.Fatal("changed policy accepted under old immutable digest")
	}
}

func TestStrictHTTPConfigurationRejectsAmbiguousCapabilities(t *testing.T) {
	for _, tc := range []struct {
		name, policy, controls, route string
		ok                            bool
	}{
		{"strict", "deny", "[]", strictSpecRoute, true},
		{"legacy", "''", "[]", strictSpecRoute, true},
		{"passthrough", "passthrough", "[]", strictSpecRoute, true},
		{"invalid policy", "unknown", "[]", strictSpecRoute, false},
		{"wildcard method", "deny", "[{method: '*', path: /health, upstream_cluster: upstream}]", strictSpecRoute, false},
		{"lowercase method", "deny", "[{method: get, path: /health, upstream_cluster: upstream}]", strictSpecRoute, false},
		{"wildcard path", "deny", "[{method: GET, path: '/health/*', upstream_cluster: upstream}]", strictSpecRoute, false},
		{"query", "deny", "[{method: GET, path: '/health?q=1', upstream_cluster: upstream}]", strictSpecRoute, false},
		{"fragment", "deny", "[{method: GET, path: '/health#x', upstream_cluster: upstream}]", strictSpecRoute, false},
		{"wildcard cluster", "deny", "[{method: GET, path: /health, upstream_cluster: '*'}]", strictSpecRoute, false},
		{"empty cluster", "deny", "[{method: GET, path: /health}]", strictSpecRoute, false},
		{"shadow business", "deny", "[{method: GET, path: /mcp, upstream_cluster: other}]", strictSpecRoute, false},
		{"duplicate control", "deny", "[{method: GET, path: /health, upstream_cluster: upstream}, {method: GET, path: /health, upstream_cluster: upstream}]", strictSpecRoute, false},
		{"work control overlap", "deny", "[]", `{path: /mcp, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: mcp, item_kind: tool_call, operating_model: black-box, upstream_cluster: upstream, allow_insecure_local: true, jsonrpc_methods: [tools/call], jsonrpc_control_methods: [tools/call]}`, false},
		{"POST blanket control", "deny", "[]", `{path: /mcp, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: mcp, item_kind: tool_call, operating_model: black-box, upstream_cluster: upstream, allow_insecure_local: true, jsonrpc_methods: [tools/call], control_http_methods: [POST]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`mediation: {inbound: {unmatched_action: %s, control_routes: %s, routes: [%s]}}`, tc.policy, tc.controls, tc.route)
			_, err := routing.ReadRouteTable(writeSidecarSpec(t, raw), "inbound")
			if (err == nil) != tc.ok {
				t.Fatalf("valid=%t err=%v", tc.ok, err)
			}
		})
	}
}

func TestStrictOperationalControlSourceSANValidation(t *testing.T) {
	for _, tc := range []struct {
		san string
		ok  bool
	}{
		{"spiffe://test/source", true}, {"source", false}, {"spiffe://test/source?query=1", false}, {"spiffe://test/source#fragment", false}, {"spiffe://user@test/source", false},
	} {
		t.Run(tc.san, func(t *testing.T) {
			raw := fmt.Sprintf(`mediation: {inbound: {unmatched_action: deny, control_routes: [{method: GET, path: /health, upstream_cluster: upstream, source_uri_san: %q}], routes: []}}`, tc.san)
			table, err := routing.ReadRouteTable(writeSidecarSpec(t, raw), "inbound")
			if (err == nil) != tc.ok {
				t.Fatalf("valid=%t err=%v", tc.ok, err)
			}
			if tc.ok {
				encoded, _ := json.Marshal(table.ControlRoutes[0])
				var wire map[string]string
				_ = json.Unmarshal(encoded, &wire)
				if wire["source_uri_san"] != "spiffe://test/source" {
					t.Fatalf("source binding lost: %s", encoded)
				}
			}
		})
	}
}
