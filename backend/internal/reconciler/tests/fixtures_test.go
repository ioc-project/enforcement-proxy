// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func deploymentContextFixture(t *testing.T) (string, string, map[string]any) {
	t.Helper()
	root := t.TempDir()
	env := filepath.Join(root, "integration.env")
	if err := os.WriteFile(env, []byte("RUNTIME_ADAPTER=envoy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	entry := map[string]any{"version": 1, "installation": "compose-stable", "project": "travel", "project_directory": root, "files": []string{filepath.Join(root, "compose.yaml"), filepath.Join(root, "runtime.yaml")}, "env_files": []string{filepath.Join(root, ".env")}, "environment_file": env, "identity_file": filepath.Join(root, "identities.yaml"), "output_directory": filepath.Join(root, "state", "installations", "compose-stable")}
	manifest := map[string]any{"version": 1, "state_directory": filepath.Join(root, "state", "supervisor"), "deployments": []any{entry}}
	path := filepath.Join(root, "enrollment.json")
	saveDeploymentManifest(t, path, manifest)
	return path, env, manifest
}

func saveDeploymentManifest(t *testing.T, path string, manifest map[string]any) {
	t.Helper()
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func httpFixture(t *testing.T) (reconciler.IdentityConfig, reconciler.ComposeModel, reconciler.EnvoyOptions) {
	t.Helper()
	ids, err := reconciler.DecodeIdentity(strings.NewReader(`mas_id: canonical-mas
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
	model := reconciler.ComposeModel{Name: "sample", Services: map[string]reconciler.ComposeService{
		"coordinator": {Environment: map[string]string{"AGENT_ROLE": "leader", "A2A_HTTP_URLS": `{"assistant":"http://worker:8000"}`, "AI_GATEWAY_BASE_URL": "https://provider.example/v1"}},
		"worker":      {Environment: map[string]string{"AGENT_ROLE": "assistant", "MCP_SERVER_URL": "http://toolbox:8001/mcp", "AI_GATEWAY_BASE_URL": "https://provider.example/v1"}},
		"toolbox":     {Environment: map[string]string{"MCP_SERVER_HOST": "127.0.0.1", "MCP_SERVER_PORT": "8001"}, NetworkMode: "service:anchor"},
		"gateway":     {NetworkMode: "service:anchor"}, "anchor": {},
	}}
	return ids, model, reconciler.EnvoyOptions{Installation: "installation", Epoch: "epoch-one", GatewayService: "gateway", GatewayHost: "envoy", ListenerPort: 8444, OutputDirectory: t.TempDir()}
}

func openShellFixture(t *testing.T) (reconciler.IdentityConfig, reconciler.ComposeModel, reconciler.EnvoyOptions, reconciler.OpenShellOptions) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	for name, service := range model.Services {
		service.Image, service.ImageID = "fixture:local", "sha256:"+strings.Repeat("a", 64)
		service.NetworkMode = ""
		service.Entrypoint = []string{"/usr/local/bin/python3"}
		service.Command = []string{"app.py"}
		service.Healthcheck = &reconciler.ComposeHealthcheck{Test: []string{"CMD", "/bin/sh", "-c", "exit 0"}}
		model.Services[name] = service
	}
	model.Services[planmodel.OpenShellClient] = model.Services["gateway"]
	policy := reconciler.OpenShellOptions{Gateway: "test", Endpoint: "https://host.docker.internal:18820", GatewayID: "gateway-actual", Audience: "urn:ioc:openshell:mediation", Middleware: "ioc-mediation", ConfigDirectory: "/trust/cli", PublicKeyFile: "/trust/gateway-public.pem", TLSDirectory: "/trust/middleware"}
	return ids, model, opts, policy
}

// Pinned get serializes names derived from map keys and omits empty config.
func openShellCanonicalPolicyFixture(t *testing.T, raw []byte) []byte {
	t.Helper()
	var policy map[string]any
	if err := json.Unmarshal(raw, &policy); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"network_policies", "network_middlewares"} {
		entries, _ := policy[field].(map[string]any)
		for key, value := range entries {
			entry := value.(map[string]any)
			if entry["name"] == nil || entry["name"] == "" {
				entry["name"] = key
			}
			if config, ok := entry["config"].(map[string]any); ok && len(config) == 0 {
				delete(entry, "config")
			}
		}
	}
	canonical, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func materializeFixture(t *testing.T) (reconciler.HTTPPlan, reconciler.EnvoyOptions) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	plan, err := reconciler.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	return plan, opts
}

func shadiFixture(t *testing.T) (reconciler.IdentityConfig, reconciler.ComposeModel, reconciler.SHADiOptions) {
	t.Helper()
	ids := reconciler.IdentityConfig{MASID: "mas-canonical", Workloads: []reconciler.WorkloadIdentity{{Reference: "compose:warehouse/service:planner", Kind: reconciler.AgentResource, AgentID: "planner-canonical"}, {Reference: "compose:warehouse/service:worker", Kind: reconciler.AgentResource, AgentID: "worker-canonical"}, {Reference: "compose:warehouse/service:tools", Kind: reconciler.MCPResource, MCPServerID: "tools-canonical"}}}
	model := reconciler.ComposeModel{Name: "warehouse", Services: map[string]reconciler.ComposeService{
		"planner":      {Environment: map[string]string{"SHADI_HOST_SERVICE": "planner-host", "SHADI_MCP_HOST_SERVICE": "planner-mcp", "A2A_HTTP_URLS": `{"worker":"http://worker:8000/shadi/execute"}`, "MCP_SERVER_URL": "http://tools:8001/mcp", "SHADI_MCP_TOOLS": `["calculate"]`}},
		"worker":       {Environment: map[string]string{"SHADI_HOST_SERVICE": "worker-host"}},
		"tools":        {Environment: map[string]string{"SHADI_MCP_HOST_SERVICE": "tools-host"}},
		"planner-host": {Environment: map[string]string{"HOST_ROLE": "ingress"}, Volumes: []reconciler.VolumeMount{{Type: "volume", Source: "planner-ipc", Target: "/run/host"}}},
		"worker-host":  {Environment: map[string]string{"HOST_ROLE": "http-executor", "HOST_EXECUTOR_URL": "http://worker:8000/shadi/execute"}},
		"planner-mcp":  {Environment: map[string]string{"MCP_ROLE": "client"}, Volumes: []reconciler.VolumeMount{{Type: "volume", Source: "planner-mcp-ipc", Target: "/run/host"}}},
		"tools-host":   {Environment: map[string]string{"MCP_ROLE": "server"}}, "verifier": {},
	}}
	// Application and host must share the existing private IPC volume.
	app := model.Services["planner"]
	app.Volumes = []reconciler.VolumeMount{{Type: "volume", Source: "planner-ipc", Target: "/run/host"}, {Type: "volume", Source: "planner-mcp-ipc", Target: "/run/mcp"}}
	model.Services["planner"] = app
	return ids, model, reconciler.SHADiOptions{Installation: "warehouse", Epoch: "epoch", OutputDirectory: filepath.Join(t.TempDir(), "installation"), VerifierService: "verifier", VerifierHost: "verifier", ListenerPort: 8443}
}
