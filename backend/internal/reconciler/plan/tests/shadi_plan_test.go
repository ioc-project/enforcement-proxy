// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"strings"
	"testing"

	planapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func TestSHADiPlanCanonicalIdentityAndCompleteTopology(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	p, err := planapi.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.SHADi.Hosts) != 4 || len(p.SHADi.Routes) != 2 {
		t.Fatalf("incomplete topology: %+v", p.SHADi)
	}
	for _, h := range p.SHADi.Hosts {
		if h.Identity.MASID != "mas-canonical" || strings.HasSuffix(h.Identity.AgentID, "-host") {
			t.Fatalf("alias replaced canonical identity: %+v", h)
		}
	}
	if p.Workloads["tools"].Environment["MCP_SERVER_ID"] != "tools-canonical" {
		t.Fatal("MCP ID not propagated")
	}
	if len(p.Workloads["planner-host"].Volumes) != 3 {
		t.Fatal("IPC or protected credentials mount missing")
	}
	var override map[string]any
	if json.Unmarshal(p.ComposeOverride, &override) != nil {
		t.Fatal("invalid override")
	}
	second, err := planapi.BuildSHADiPlan(ids, model, opts)
	if err != nil || second.Generation != p.Generation {
		t.Fatal("unstable generation")
	}
}

func TestSHADiMissingFactsStayInactive(t *testing.T) {
	for _, mutate := range []func(planapi.ComposeModel){func(m planapi.ComposeModel) { delete(m.Services["planner"].Environment, "SHADI_MCP_TOOLS") }, func(m planapi.ComposeModel) {
		m.Services["worker-host"].Environment["HOST_EXECUTOR_URL"] = "http://unscoped:8000/run"
	}, func(m planapi.ComposeModel) { s := m.Services["planner"]; s.Volumes = nil; m.Services["planner"] = s }} {
		ids, model, opts := shadiFixture(t)
		mutate(model)
		if _, err := planapi.BuildSHADiPlan(ids, model, opts); err == nil {
			t.Fatal("incomplete deployment activated")
		}
	}
}
