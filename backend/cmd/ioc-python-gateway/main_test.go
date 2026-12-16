// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/tls"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func sample(t *testing.T) (input, plan.EnvoyOptions) {
	t.Helper()
	return input{Name: "radar", Port: 18444, MAS: "mas", Agents: map[string]string{"supervisor": "one", "analyst": "two"}, Providers: []declaration.ExternalIdentity{{Setting: "OPENAI_BASE_URL", AgentID: "provider"}}, Settings: map[string]string{"OPENAI_BASE_URL": "https://model.test/v1", "MCP_SERVER_URL": "http://host.docker.internal:9000/mcp"}, MCPHost: "host.docker.internal", MCPID: "mcp"}, plan.EnvoyOptions{Installation: "radar", Epoch: "new", ListenerPort: 18444, GatewayService: "gateway", GatewayHost: "127.0.0.1", HostGateway: "192.0.2.1", OutputDirectory: t.TempDir()}
}

func TestSeparateCredentialSlots(t *testing.T) {
	in, opts := sample(t)
	p, err := build(in, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Routes) != 6 || len(p.SourceSANs) != 2 || p.SourceSANs["client-supervisor"] == p.SourceSANs["client-analyst"] {
		t.Fatal("wrong route or source count")
	}
	if _, err := material.MaterializeHTTPPlan(p, opts); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(opts.OutputDirectory, "generations", p.Generation)
	if _, err = envoy.ReadRouteTable(filepath.Join(root, "envoy", "sidecar-spec.yaml"), "outbound"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = clients(dir, root, in, p); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "clients.json"))
	var exported struct{ Routes map[string]map[string]string }
	if err != nil || json.Unmarshal(raw, &exported) != nil {
		t.Fatal("missing client manifest")
	}
	for key, id := range in.Agents {
		slot := "client-" + key
		path := filepath.Join(dir, slot)
		pair, err := tls.LoadX509KeyPair(filepath.Join(path, "client.crt"), filepath.Join(path, "client.key"))
		if err != nil {
			t.Fatal(err)
		}
		if len(exported.Routes[key]) != 2 || len(pair.Leaf.URIs) != 1 || pair.Leaf.URIs[0].String() != p.SourceSANs[slot] {
			t.Fatal("bad client export")
		}
		for _, route := range p.Routes {
			if route.SourceAgentID == id && (route.SourceURISAN != pair.Leaf.URIs[0].String() || route.MASID != "mas") {
				t.Fatal("wrong source binding")
			}
		}
	}
}

func TestInvalidSourcesAndTargets(t *testing.T) {
	for _, modify := range []func(*input){
		func(i *input) { i.InternalPort = i.Port },
		func(i *input) { i.InternalPort = 65536 },
		func(i *input) { i.Agents["../x"] = "x" },
		func(i *input) { i.Agents["duplicate"] = "one" },
		func(i *input) { i.Settings["OTHER"] = "http://unexpected" },
		func(i *input) { i.Providers = nil },
		func(i *input) { i.MCPHost = "other.test" },
	} {
		in, opts := sample(t)
		modify(&in)
		if _, err := build(in, opts); err == nil {
			t.Fatal("invalid declaration accepted")
		}
	}
}
