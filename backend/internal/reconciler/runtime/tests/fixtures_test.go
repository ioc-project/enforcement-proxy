// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"os"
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

func saveIdentity(t *testing.T, path string, ids declaration.IdentityConfig) {
	t.Helper()
	b, _ := json.Marshal(ids)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}
