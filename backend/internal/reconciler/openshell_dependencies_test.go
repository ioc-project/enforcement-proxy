// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"reflect"
	"testing"
)

func TestOpenShellStartupGroupsWaitForAllDependencyReplicas(t *testing.T) {
	workloads := map[string]OpenShellWorkload{
		"agent-0":  {Service: "agent", Dependencies: []string{"mcp"}},
		"mcp-1":    {Service: "mcp"},
		"mcp-0":    {Service: "mcp"},
		"caller-0": {Service: "caller", Dependencies: []string{"agent"}},
	}
	groups, err := openShellStartupGroups(workloads)
	want := [][]string{{"mcp-0", "mcp-1"}, {"agent-0"}, {"caller-0"}}
	if err != nil || !reflect.DeepEqual(groups, want) {
		t.Fatal("startup did not respect complete dependency services", groups, err)
	}
	workloads["mcp-0"] = OpenShellWorkload{Service: "mcp", Dependencies: []string{"agent"}}
	if _, err := openShellStartupGroups(workloads); err == nil {
		t.Fatal("cyclic startup accepted")
	}
	delete(workloads, "mcp-0")
	delete(workloads, "mcp-1")
	if _, err := openShellStartupGroups(workloads); err == nil {
		t.Fatal("missing startup dependency accepted")
	}
}

func TestOpenShellPlanRejectsUnsupportedDependencySemantics(t *testing.T) {
	optional := false
	for _, dependency := range []ComposeDependency{
		{Condition: "service_started"},
		{Condition: "service_completed_successfully"},
		{Condition: "service_healthy", Required: &optional},
		{Condition: "service_healthy", Restart: true},
	} {
		ids, model, opts, policy := openShellFixture(t)
		worker := model.Services["worker"]
		worker.DependsOn = map[string]ComposeDependency{"coordinator": dependency}
		model.Services["worker"] = worker
		if _, err := BuildOpenShellPlan(ids, model, opts, policy); err == nil {
			t.Fatal("unsupported dependency behavior silently discarded", dependency)
		}
	}
	ids, model, opts, policy := openShellFixture(t)
	worker, coordinator := model.Services["worker"], model.Services["coordinator"]
	worker.DependsOn = map[string]ComposeDependency{"coordinator": {Condition: "service_healthy"}}
	coordinator.DependsOn = map[string]ComposeDependency{"worker": {Condition: "service_healthy"}}
	model.Services["worker"], model.Services["coordinator"] = worker, coordinator
	if _, err := BuildOpenShellPlan(ids, model, opts, policy); err == nil {
		t.Fatal("cyclic Compose dependencies accepted")
	}
}
