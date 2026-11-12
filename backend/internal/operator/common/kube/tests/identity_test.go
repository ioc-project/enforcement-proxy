// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package kube_test

import (
	"testing"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestCanonicalIdentityKindChangeClearsOppositeID(t *testing.T) {
	_, _, dep := optest.Fixture(t)
	if err := kube.PatchEnvironment(dep, reconciler.WorkloadIdentity{Kind: reconciler.AgentResource, AgentID: "owner-agent"}, "owner-mas"); err != nil {
		t.Fatal(err)
	}
	if err := kube.PatchEnvironment(dep, reconciler.WorkloadIdentity{Kind: reconciler.MCPResource, MCPServerID: "owner-tools"}, "owner-mas"); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, env := range dep.Spec.Template.Spec.Containers[0].Env {
		values[env.Name] = env.Value
	}
	if values["AGENT_ID"] != "" || values["MCP_SERVER_ID"] != "owner-tools" {
		t.Fatal("prior agent identity survived MCP role update")
	}
	if err := kube.PatchEnvironment(dep, reconciler.WorkloadIdentity{Kind: reconciler.AgentResource, AgentID: "replacement-agent"}, "owner-mas"); err != nil {
		t.Fatal(err)
	}
	for _, env := range dep.Spec.Template.Spec.Containers[0].Env {
		values[env.Name] = env.Value
	}
	if values["MCP_SERVER_ID"] != "" || values["AGENT_ID"] != "replacement-agent" {
		t.Fatal("prior MCP identity survived agent role update")
	}
}
