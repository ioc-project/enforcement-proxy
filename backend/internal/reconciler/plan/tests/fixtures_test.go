// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	planapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func openShellFixture(t *testing.T) (declaration.IdentityConfig, planapi.ComposeModel, planapi.EnvoyOptions, planapi.OpenShellOptions) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	for name, service := range model.Services {
		service.Image, service.ImageID = "fixture:local", "sha256:"+strings.Repeat("a", 64)
		service.NetworkMode = ""
		service.Entrypoint = []string{"/usr/local/bin/python3"}
		service.Command = []string{"app.py"}
		service.Healthcheck = &planapi.ComposeHealthcheck{Test: []string{"CMD", "/bin/sh", "-c", "exit 0"}}
		model.Services[name] = service
	}
	model.Services[planapi.OpenShellClient] = model.Services["gateway"]
	policy := planapi.OpenShellOptions{Gateway: "test", Endpoint: "https://host.docker.internal:18820", GatewayID: "gateway-actual", Audience: "urn:ioc:openshell:mediation", Middleware: "ioc-mediation", ConfigDirectory: "/trust/cli", PublicKeyFile: "/trust/gateway-public.pem", TLSDirectory: "/trust/middleware"}
	return ids, model, opts, policy
}

func replicaModelFixture(t *testing.T) (declaration.IdentityConfig, planapi.ComposeModel, planapi.ReplicaOptions) {
	t.Helper()
	two := 2
	three := 3
	ids := declaration.IdentityConfig{Workspace: "default", MASID: "declared-mas", Workloads: []declaration.WorkloadIdentity{{Reference: "compose:project/service:caller", Kind: declaration.AgentResource, AgentID: "declared-agent"}, {Reference: "compose:project/service:tools", Kind: declaration.MCPResource, MCPServerID: "declared-tools"}}}
	service := func() planapi.ComposeService {
		return planapi.ComposeService{Image: "image:selected", ImageID: "sha256:" + strings.Repeat("a", 64), Entrypoint: []string{"/app/server"}, Environment: map[string]string{}}
	}
	caller := service()
	caller.Scale = &two
	caller.Environment["MCP_SERVER_URL"] = "http://tools:8001/mcp"
	tool := service()
	tool.Deploy.Replicas = &three
	model := planapi.ComposeModel{Name: "project", Services: map[string]planapi.ComposeService{"caller": caller, "tools": tool, "gateway": service()}}
	return ids, model, planapi.ReplicaOptions{Bootstrap: "posix", Installation: "installation", Epoch: "epoch", OutputDirectory: t.TempDir(), GatewayService: "gateway"}
}

func buildReplicaFixture(t *testing.T) (planapi.HTTPPlan, planapi.ReplicaOptions) {
	t.Helper()
	ids, model, options := replicaModelFixture(t)
	exp, err := planapi.ExpandDockerReplicas(ids, model, options)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planapi.BuildHTTPPlan(ids, exp.Model, planapi.EnvoyOptions{ReplicaSources: exp.ReplicaSources, Installation: options.Installation, Epoch: options.Epoch, OutputDirectory: options.OutputDirectory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444})
	if err != nil {
		t.Fatal(err)
	}
	plan.Replicas = exp
	plan.ComposeOverride, err = planapi.MergeReplicaOverride(plan, exp, options.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	return plan, options
}
