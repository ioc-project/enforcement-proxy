// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package topology_test

import (
	"reflect"
	"testing"

	middleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	topology "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func TestStartupWaitsForCanonicalMCPControlDependencies(t *testing.T) {
	p := topology.Plan{Workloads: map[string]topology.Workload{
		"a-agent": {Identity: reconciler.WorkloadIdentity{Kind: reconciler.AgentResource, AgentID: "agent"}, Routes: []middleware.Route{
			{Protocol: "mcp", Control: true, DestinationAgentID: "canonical-mcp"},
			{Protocol: "a2a", DestinationAgentID: "other-agent"},
		}},
		"b-independent": {Identity: reconciler.WorkloadIdentity{Kind: reconciler.AgentResource, AgentID: "other-agent"}},
		"z-mcp":         {Identity: reconciler.WorkloadIdentity{Kind: reconciler.MCPResource, MCPServerID: "canonical-mcp"}},
	}}
	groups, err := p.StartupGroups()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"b-independent", "z-mcp"}, {"a-agent"}}
	if !reflect.DeepEqual(groups, want) {
		t.Fatalf("groups=%v want %v", groups, want)
	}
}

func TestStartupRejectsMissingOrCyclicControlDependencies(t *testing.T) {
	for _, cycle := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "cycle"}[cycle], func(t *testing.T) {
			p := topology.Plan{Workloads: map[string]topology.Workload{
				"first": {Identity: reconciler.WorkloadIdentity{Kind: reconciler.MCPResource, MCPServerID: "one"}, Routes: []middleware.Route{
					{Protocol: "mcp", Control: true, DestinationAgentID: "two"},
				}},
			}}
			if cycle {
				p.Workloads["second"] = topology.Workload{Identity: reconciler.WorkloadIdentity{Kind: reconciler.MCPResource, MCPServerID: "two"}, Routes: []middleware.Route{
					{Protocol: "mcp", Control: true, DestinationAgentID: "one"},
				}}
			}
			if _, err := p.StartupGroups(); err == nil {
				t.Fatal("unsafe startup dependency accepted")
			}
		})
	}
}
