// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package application_test

import (
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/fixtures/adaptersetup/internal/application"
	"path/filepath"
	"testing"
)

func TestProtocolPlanRetainsExplicitCanonicalIDsAndRealTransportIntegration(t *testing.T) {
	plan, _, err := application.Plan(filepath.Join(t.TempDir(), "material"), "unique-epoch", "/real-host")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.SHADi.Hosts) != 4 || len(plan.SHADi.Routes) != 3 {
		t.Fatal("incomplete protocol topology")
	}
	for name, host := range plan.SHADi.Hosts {
		if host.Identity.MASID != "fixture-mas" || host.Identity.AgentID != name || host.Identity.DID != "" {
			t.Fatalf("unissued or incorrect canonical host: %+v", host)
		}
		if name != "fixture-source" && host.Executor != "http://"+name+"-app:8080/agent-execute" {
			t.Fatal("executor not scoped to explicit workload")
		}
	}
	if plan.Generation == "" {
		t.Fatal("missing immutable generation")
	}
}
