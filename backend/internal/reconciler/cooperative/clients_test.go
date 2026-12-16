// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cooperative

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func sample(t *testing.T) (Input, plan.EnvoyOptions) {
	t.Helper()
	return Input{Name: "radar", Port: 18444, MAS: "mas", Agents: map[string]string{"supervisor": "one", "analyst": "two"}, Providers: []declaration.ExternalIdentity{{Setting: "OPENAI_BASE_URL", AgentID: "provider"}}, Settings: map[string]string{"OPENAI_BASE_URL": "https://model.test/v1", "MCP_SERVER_URL": "http://host.docker.internal:9000/mcp"}, MCPHost: "host.docker.internal", MCPID: "mcp"}, plan.EnvoyOptions{Installation: "radar", Epoch: "new", ListenerPort: 18444, GatewayService: "gateway", GatewayHost: "127.0.0.1", HostGateway: "192.0.2.1", OutputDirectory: t.TempDir()}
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

func TestProbeAllClientsOnStockEnvoy(t *testing.T) {
	in, opts := sample(t)
	opts.LocalMaterial = true
	p, err := build(in, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = material.MaterializeHTTPPlan(p, opts); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(opts.OutputDirectory, "generations", p.Generation)
	dir := t.TempDir()
	if err = clients(dir, root, in, p); err != nil {
		t.Fatal(err)
	}
	bootstrap, err := os.ReadFile(filepath.Join(root, "envoy", "envoy.yaml"))
	if err != nil || !bytes.Contains(bootstrap, []byte("/tmp/envoy/server.crt")) || !bytes.Contains(bootstrap, []byte("/tmp/control/control.json")) {
		t.Fatal("stock Envoy must use the ephemeral gateway paths", err)
	}
	server, err := tls.LoadX509KeyPair(filepath.Join(root, "envoy", "server.crt"), filepath.Join(root, "envoy", "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{server}, ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(2 * time.Second))
			_ = c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	in.Port = listener.Addr().(*net.TCPAddr).Port
	if err = ProbeClients(in, dir); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(dir, "client-analyst", "client.key")); err != nil {
		t.Fatal(err)
	}
	if err = ProbeClients(in, dir); err == nil {
		t.Fatal("incomplete key set reported ready")
	}
}

func TestInvalidSourcesAndTargets(t *testing.T) {
	for _, modify := range []func(*Input){
		func(i *Input) { i.InternalPort = i.Port },
		func(i *Input) { i.InternalPort = 65536 },
		func(i *Input) { i.Agents["../x"] = "x" },
		func(i *Input) { i.Agents["duplicate"] = "one" },
		func(i *Input) { i.Settings["OTHER"] = "http://unexpected" },
		func(i *Input) { i.Providers = nil },
		func(i *Input) { i.MCPHost = "other.test" },
	} {
		in, opts := sample(t)
		modify(&in)
		if _, err := build(in, opts); err == nil {
			t.Fatal("invalid declaration accepted")
		}
	}
}

func TestSharedInputContract(t *testing.T) {
	in, _ := sample(t)
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Input
	if err := Decode(raw, &decoded); err != nil || decoded.Agents["analyst"] != "two" {
		t.Fatal("invalid input round trip", err)
	}
	for _, bad := range []string{string(raw) + "{}", string(raw) + "trailing", `{"Agents":{},"Unrecognized":true}`} {
		if Decode([]byte(bad), new(Input)) == nil {
			t.Fatal("ambiguous input accepted")
		}
	}
}

func TestRejectCredentialDirectoryAliases(t *testing.T) {
	in, opts := sample(t)
	in.Agents["Analyst"] = "third"
	if _, err := build(in, opts); err == nil {
		t.Fatal("case alias could overwrite another client certificate")
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if Decode(raw, new(Input)) == nil {
		t.Fatal("operator accepted ambiguous agent slots")
	}
}

func TestReservedMCPHostRejectedAtDecode(t *testing.T) {
	in, _ := sample(t)
	for _, host := range []string{"gateway", "CLIENT-Analyst", "2001:db8::1", "bad%20host"} {
		in.MCPHost = host
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		if Decode(raw, new(Input)) == nil {
			t.Fatalf("accepted invalid MCP host %q", host)
		}
	}
}
