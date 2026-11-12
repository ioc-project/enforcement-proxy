// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"path/filepath"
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

func shadiFixture(t *testing.T) (declaration.IdentityConfig, planapi.ComposeModel, planapi.SHADiOptions) {
	t.Helper()
	ids := declaration.IdentityConfig{MASID: "mas-canonical", Workloads: []declaration.WorkloadIdentity{{Reference: "compose:warehouse/service:planner", Kind: declaration.AgentResource, AgentID: "planner-canonical"}, {Reference: "compose:warehouse/service:worker", Kind: declaration.AgentResource, AgentID: "worker-canonical"}, {Reference: "compose:warehouse/service:tools", Kind: declaration.MCPResource, MCPServerID: "tools-canonical"}}}
	model := planapi.ComposeModel{Name: "warehouse", Services: map[string]planapi.ComposeService{
		"planner":      {Environment: map[string]string{"SHADI_HOST_SERVICE": "planner-host", "SHADI_MCP_HOST_SERVICE": "planner-mcp", "A2A_HTTP_URLS": `{"worker":"http://worker:8000/shadi/execute"}`, "MCP_SERVER_URL": "http://tools:8001/mcp", "SHADI_MCP_TOOLS": `["calculate"]`}},
		"worker":       {Environment: map[string]string{"SHADI_HOST_SERVICE": "worker-host"}},
		"tools":        {Environment: map[string]string{"SHADI_MCP_HOST_SERVICE": "tools-host"}},
		"planner-host": {Environment: map[string]string{"HOST_ROLE": "ingress"}, Volumes: []planapi.VolumeMount{{Type: "volume", Source: "planner-ipc", Target: "/run/host"}}},
		"worker-host":  {Environment: map[string]string{"HOST_ROLE": "http-executor", "HOST_EXECUTOR_URL": "http://worker:8000/shadi/execute"}},
		"planner-mcp":  {Environment: map[string]string{"MCP_ROLE": "client"}, Volumes: []planapi.VolumeMount{{Type: "volume", Source: "planner-mcp-ipc", Target: "/run/host"}}},
		"tools-host":   {Environment: map[string]string{"MCP_ROLE": "server"}}, "verifier": {},
	}}
	// Application and host must share the existing private IPC volume.
	app := model.Services["planner"]
	app.Volumes = []planapi.VolumeMount{{Type: "volume", Source: "planner-ipc", Target: "/run/host"}, {Type: "volume", Source: "planner-mcp-ipc", Target: "/run/mcp"}}
	model.Services["planner"] = app
	return ids, model, planapi.SHADiOptions{Installation: "warehouse", Epoch: "epoch", OutputDirectory: filepath.Join(t.TempDir(), "installation"), VerifierService: "verifier", VerifierHost: "verifier", ListenerPort: 8443}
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
