// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"reflect"
	"strings"
	"testing"
)

func TestBindUsesDeclaredIDsForExactScopedWorkloads(t *testing.T) {
	config, err := DecodeIdentity(strings.NewReader(declaredIdentities))
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{Installation: "installation-a", Platform: "docker", Owner: "travel-prod"}
	observed := []ObservedWorkload{
		{Reference: "compose:travel-prod/service:tools-api", OwnerUID: "tools-owner"},
		{Reference: "compose:travel-prod/service:planner-api", OwnerUID: "planner-owner"},
	}
	got, err := Bind(config, scope, observed)
	if err != nil {
		t.Fatal(err)
	}
	if got.MASID != "mas-canonical" || got.Workspace != "default" || len(got.Workloads) != 2 {
		t.Fatalf("incorrect bound identity: %#v", got)
	}
	wantAgent := map[string]string{"MAS_ID": "mas-canonical", "AGENT_ID": "agent-canonical", "WORKSPACE": "default"}
	wantMCP := map[string]string{"MAS_ID": "mas-canonical", "MCP_SERVER_ID": "mcp-canonical", "WORKSPACE": "default"}
	if !reflect.DeepEqual(got.Workloads[0].Environment, wantAgent) || !reflect.DeepEqual(got.Workloads[1].Environment, wantMCP) {
		t.Fatalf("wrong generated workload identity: %#v", got.Workloads)
	}
	if got.Workloads[0].OwnerUID != "planner-owner" || got.Workloads[1].Kind != MCPResource {
		t.Fatalf("lost owner/kind binding: %#v", got.Workloads)
	}
	observed[0], observed[1] = observed[1], observed[0]
	reordered, err := Bind(config, scope, observed)
	if err != nil || !reflect.DeepEqual(got, reordered) {
		t.Fatalf("inventory order changed binding: %v", err)
	}
	config.Workloads[0].AgentID = "replacement-agent"
	replaced, err := Bind(config, scope, observed)
	if err != nil || replaced.Fingerprint == got.Fingerprint || replaced.Workloads[0].Environment["AGENT_ID"] != "replacement-agent" {
		t.Fatalf("replacement did not produce new binding: %#v, %v", replaced, err)
	}
	if got.Workloads[0].Environment["AGENT_ID"] != "agent-canonical" {
		t.Fatal("replacement mutated old generation")
	}
	observed[0].OwnerUID = "replacement-owner"
	physical, err := Bind(config, scope, observed)
	if err != nil || physical.Fingerprint == replaced.Fingerprint {
		t.Fatalf("owner replacement must change binding: %v", err)
	}
}

func TestBindRejectsMissingAmbiguousAndOutOfScopeWorkloads(t *testing.T) {
	config, err := DecodeIdentity(strings.NewReader(declaredIdentities))
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{Installation: "installation-a", Platform: "docker", Owner: "travel-prod"}
	planner := ObservedWorkload{Reference: "compose:travel-prod/service:planner-api", OwnerUID: "planner-owner"}
	tools := ObservedWorkload{Reference: "compose:travel-prod/service:tools-api", OwnerUID: "tools-owner"}
	cases := []struct {
		name      string
		scope     Scope
		inventory []ObservedWorkload
	}{
		{"absent", scope, []ObservedWorkload{planner}},
		{"ambiguous", scope, []ObservedWorkload{planner, planner, tools}},
		{"missing owner", scope, []ObservedWorkload{{Reference: planner.Reference}, tools}},
		{"wrong project", Scope{Installation: "installation-a", Platform: "docker", Owner: "other"}, []ObservedWorkload{planner, tools}},
		{"wrong platform", Scope{Installation: "installation-a", Platform: "kubernetes", Owner: "travel-prod"}, []ObservedWorkload{planner, tools}},
		{"no installation", Scope{Platform: "docker", Owner: "travel-prod"}, []ObservedWorkload{planner, tools}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Bind(config, tc.scope, tc.inventory)
			if err == nil || !reflect.DeepEqual(got, Binding{}) {
				t.Fatalf("invalid inventory created usable binding: %#v, %v", got, err)
			}
		})
	}
}

func TestBindSupportsDifferentMASAndKubernetesOwnerWithoutNameMatching(t *testing.T) {
	config := IdentityConfig{MASID: "another-mas", Workloads: []WorkloadIdentity{{Reference: "kubernetes:production/Deployment:worker", Kind: AgentResource, AgentID: "unrelated-canonical-agent"}}}
	scope := Scope{Installation: "cluster-a", Platform: "kubernetes", Owner: "production"}
	got, err := Bind(config, scope, []ObservedWorkload{{Reference: "kubernetes:production/Deployment:worker", OwnerUID: "deployment-uid"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Workloads[0].Environment["MAS_ID"] != "another-mas" || got.Workloads[0].Environment["AGENT_ID"] != "unrelated-canonical-agent" {
		t.Fatalf("IDs were inferred from deployment names: %#v", got)
	}
	config.Workloads = []WorkloadIdentity{}
	removed, err := Bind(config, scope, nil)
	if err != nil || len(removed.Workloads) != 0 || removed.Fingerprint == got.Fingerprint {
		t.Fatalf("explicit removal did not produce empty new binding: %#v, %v", removed, err)
	}
}
