// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package configuration_test

import (
	"testing"

	configuration "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/configuration"
)

func TestMCPRouteConfigRequiresExplicitBoundedTools(t *testing.T) {
	for _, route := range []configuration.Route{
		{Source: "sender", Destination: "receiver", Protocol: "mcp"},
		{Source: "sender", Destination: "receiver", Protocol: "other", Tools: []string{"calculate"}},
		{Source: "sender", Destination: "receiver", Tools: []string{"calculate"}},
		{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"*"}},
		{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"calculate", "calculate"}},
	} {
		c := testConfig()
		c.Routes = append(c.Routes, route)
		if c.Validate() == nil {
			t.Fatalf("accepted %+v", route)
		}
	}
}

func testConfig() configuration.Config {
	return configuration.Config{Hosts: []configuration.Host{
		{CertificateURI: "spiffe://test/sender", MASID: "mas", AgentID: "agent-a", LocalAgent: "sender", DID: "did:key:sender", SLIMName: "test/mas/sender"},
		{CertificateURI: "spiffe://test/receiver", MASID: "mas", AgentID: "agent-b", LocalAgent: "receiver", DID: "did:key:receiver", SLIMName: "test/mas/receiver"},
	}, Routes: []configuration.Route{{Source: "sender", Destination: "receiver"}}}
}
