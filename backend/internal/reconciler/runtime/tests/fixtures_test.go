// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func httpFixture(t *testing.T) (declaration.IdentityConfig, planmodel.ComposeModel, planmodel.EnvoyOptions) {
	t.Helper()
	ids, err := declaration.DecodeIdentity(strings.NewReader(`mas_id: canonical-mas
workloads:
  - {workload_ref: 'compose:sample/service:coordinator', kind: agent, agent_id: canonical-caller}
  - {workload_ref: 'compose:sample/service:worker', kind: agent, agent_id: canonical-worker}
  - {workload_ref: 'compose:sample/service:toolbox', kind: mcp_server, mcp_server_id: canonical-tools}
external_destinations:
  - {setting: AI_GATEWAY_BASE_URL, agent_id: canonical-provider}
`))
	if err != nil {
		t.Fatal(err)
	}
	model := planmodel.ComposeModel{Name: "sample", Services: map[string]planmodel.ComposeService{
		"coordinator": {Environment: map[string]string{"AGENT_ROLE": "leader", "A2A_HTTP_URLS": `{"assistant":"http://worker:8000"}`, "AI_GATEWAY_BASE_URL": "https://provider.example/v1"}},
		"worker":      {Environment: map[string]string{"AGENT_ROLE": "assistant", "MCP_SERVER_URL": "http://toolbox:8001/mcp", "AI_GATEWAY_BASE_URL": "https://provider.example/v1"}},
		"toolbox":     {Environment: map[string]string{"MCP_SERVER_HOST": "127.0.0.1", "MCP_SERVER_PORT": "8001"}, NetworkMode: "service:anchor"},
		"gateway":     {NetworkMode: "service:anchor"}, "anchor": {},
	}}
	return ids, model, planmodel.EnvoyOptions{Installation: "installation", Epoch: "epoch-one", GatewayService: "gateway", GatewayHost: "envoy", ListenerPort: 8444, OutputDirectory: t.TempDir()}
}

func materializeFixture(t *testing.T) (planmodel.HTTPPlan, planmodel.EnvoyOptions) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	plan, err := planmodel.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	return plan, opts
}

func shadiFixture(t *testing.T) (declaration.IdentityConfig, planmodel.ComposeModel, planmodel.SHADiOptions) {
	t.Helper()
	ids := declaration.IdentityConfig{MASID: "mas-canonical", Workloads: []declaration.WorkloadIdentity{{Reference: "compose:warehouse/service:planner", Kind: declaration.AgentResource, AgentID: "planner-canonical"}, {Reference: "compose:warehouse/service:worker", Kind: declaration.AgentResource, AgentID: "worker-canonical"}, {Reference: "compose:warehouse/service:tools", Kind: declaration.MCPResource, MCPServerID: "tools-canonical"}}}
	model := planmodel.ComposeModel{Name: "warehouse", Services: map[string]planmodel.ComposeService{
		"planner":      {Environment: map[string]string{"SHADI_HOST_SERVICE": "planner-host", "SHADI_MCP_HOST_SERVICE": "planner-mcp", "A2A_HTTP_URLS": `{"worker":"http://worker:8000/shadi/execute"}`, "MCP_SERVER_URL": "http://tools:8001/mcp", "SHADI_MCP_TOOLS": `["calculate"]`}},
		"worker":       {Environment: map[string]string{"SHADI_HOST_SERVICE": "worker-host"}},
		"tools":        {Environment: map[string]string{"SHADI_MCP_HOST_SERVICE": "tools-host"}},
		"planner-host": {Environment: map[string]string{"HOST_ROLE": "ingress"}, Volumes: []planmodel.VolumeMount{{Type: "volume", Source: "planner-ipc", Target: "/run/host"}}},
		"worker-host":  {Environment: map[string]string{"HOST_ROLE": "http-executor", "HOST_EXECUTOR_URL": "http://worker:8000/shadi/execute"}},
		"planner-mcp":  {Environment: map[string]string{"MCP_ROLE": "client"}, Volumes: []planmodel.VolumeMount{{Type: "volume", Source: "planner-mcp-ipc", Target: "/run/host"}}},
		"tools-host":   {Environment: map[string]string{"MCP_ROLE": "server"}}, "verifier": {},
	}}
	// Application and host must share the existing private IPC volume.
	app := model.Services["planner"]
	app.Volumes = []planmodel.VolumeMount{{Type: "volume", Source: "planner-ipc", Target: "/run/host"}, {Type: "volume", Source: "planner-mcp-ipc", Target: "/run/mcp"}}
	model.Services["planner"] = app
	return ids, model, planmodel.SHADiOptions{Installation: "warehouse", Epoch: "epoch", OutputDirectory: filepath.Join(t.TempDir(), "installation"), VerifierService: "verifier", VerifierHost: "verifier", ListenerPort: 8443}
}

func saveIdentity(t *testing.T, path string, ids declaration.IdentityConfig) {
	t.Helper()
	b, _ := json.Marshal(ids)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}
