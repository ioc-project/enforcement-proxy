// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	planapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	"testing"
)

func TestContainedSHADiGeneratesExactProviderIdentityAndIPC(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	opts.QualifiedIPC = true
	ids.ExternalDestinations = []declaration.ExternalIdentity{{Setting: "OPENAI_BASE_URL", AgentID: "canonical-provider"}}
	model.Services["planner"].Environment["OPENAI_BASE_URL"] = "https://provider.example/v1"
	p, err := planapi.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	config := p.SHADi.Providers["planner"]
	if config.MASID != ids.MASID || config.Source != "planner-canonical" || len(config.Routes) != 1 {
		t.Fatalf("wrong identity/routes: %+v", config)
	}
	route := config.Routes[0]
	if route.URL != "https://provider.example/v1/chat/completions" || route.Destination != "canonical-provider" || route.Path != "/providers/openai_base_url/chat/completions" {
		t.Fatalf("wrong destination: %+v", route)
	}
	if p.SHADi.ProviderHosts["planner"] == "" || p.Workloads["planner"].Environment["IOC_SHADI_PROVIDER_SOCKET"] != "/run/provider/http.sock" {
		t.Fatal("missing private IPC")
	}
	delete(model.Services["planner"].Environment, "OPENAI_BASE_URL")
	changed, err := planapi.BuildSHADiPlan(ids, model, opts)
	if err != nil || changed.Generation == p.Generation {
		t.Fatal("provider removal did not replace generation")
	}
}
func TestContainedSHADiRejectsProviderWithoutCanonicalIdentity(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	opts.QualifiedIPC = true
	model.Services["planner"].Environment["OPENAI_BASE_URL"] = "https://provider.example/v1"
	if _, err := planapi.BuildSHADiPlan(ids, model, opts); err == nil {
		t.Fatal("invented provider identity")
	}
}
