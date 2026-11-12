// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package configuration_test

import (
	"testing"

	configuration "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func TestMCPControlConfigurationCannotAdmitBusinessOrArbitraryHTTP(t *testing.T) {
	for _, method := range []string{"POST", "GET", "DELETE", "PUT"} {
		for _, rpc := range [][]string{nil, {"tools/call"}, {"unknown"}} {
			config := fixtureConfig()
			r := &config.Sandboxes[0].Routes[0]
			r.Protocol, r.ItemKind, r.ActivityContext = "mcp", "tool_call", "mcp_observe"
			r.Control, r.Method, r.JSONRPCMethods = true, method, rpc
			valid := (method == "GET" || method == "DELETE") && len(rpc) == 0
			if err := config.Validate(); (err == nil) != valid {
				t.Fatalf("unexpected control validation: method=%s rpc=%v err=%v", method, rpc, err)
			}
		}
	}
}

func fixtureConfig() configuration.Config {
	return configuration.Config{GatewayID: "gateway", Audience: "audience", PublicKeyFile: "/public.pem", Activation: &runtimegate.Reference{Path: "/control", Epoch: "epoch", Generation: "generation"}, Sandboxes: []configuration.Sandbox{{ID: "sandbox", MASID: "canonical-mas", AgentID: "canonical-source", Routes: []configuration.Route{{Scheme: "https", Host: "model.example", Port: 443, Method: "POST", Path: "/v1/chat/completions", DestinationAgentID: "canonical-llm", Protocol: "llm", ItemKind: "l9_message", ActivityContext: "http"}}}}}
}
