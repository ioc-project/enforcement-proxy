// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	cf "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/grpc"
)

type observer struct {
	cf.UnimplementedEnforcementServer
	mu               sync.Mutex
	decisions, calls map[string]int
	records          chan *cf.AuditRecord
}

func (o *observer) GetDisposition(_ context.Context, r *cf.GetDispositionRequest) (*cf.GetDispositionResponse, error) {
	p := r.GetPayload()
	o.mu.Lock()
	defer o.mu.Unlock()
	o.decisions[p.GetSourceAgentId()+"/"+p.GetTraceId()+"/"+p.GetSpanId()]++
	reply := &cf.GetDispositionResponse{Action: cf.GetDispositionResponse_ACTION_ALLOW}
	if p.GetSourceAgentId() == "denied" {
		reply.Action = cf.GetDispositionResponse_ACTION_BLOCK
	}
	return reply, nil
}

func (o *observer) AppendAuditRecord(_ context.Context, r *cf.AppendAuditRecordRequest) (*cf.AppendAuditRecordResponse, error) {
	o.records <- r.GetRecord()
	return &cf.AppendAuditRecordResponse{AuditRecordId: r.GetRecord().GetAuditRecordId()}, nil
}

// Docker Desktop can reach these loopback-only test doubles through its host alias.
func TestLocalPythonEnvoy(t *testing.T) {
	if os.Getenv("IOC_TEST_PYTHON_GATEWAY") != "1" {
		t.Skip("opt-in Docker Desktop test")
	}
	o := &observer{decisions: map[string]int{}, calls: map[string]int{}, records: make(chan *cf.AuditRecord, 32)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.calls[r.URL.Path]++
		if r.URL.Path == "/v1/chat/completions" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"demo","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			return
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	listen := func() net.Listener {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	listener := listen()
	fabric := grpc.NewServer()
	cf.RegisterEnforcementServer(fabric, o)
	go fabric.Serve(listener)
	defer fabric.Stop()
	port := listen()
	gatewayPort := port.Addr().(*net.TCPAddr).Port
	port.Close()
	dir := t.TempDir()
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	upstream := strings.Replace(server.URL, "127.0.0.1", "host.docker.internal", 1)
	config := fmt.Sprintf(`version: 2
name: radar
runtime: {type: python, port: %d, command: [python3, app.py]}
mas: {mode: existing, id: test-mas}
fabric: {enforcement_address: "host.docker.internal:%d"}
proxy: {environment: {CF_ENFORCEMENT_ALLOW_PLAINTEXT: "true"}}
agents:
  - {key: supervisor, id: caller}
  - {key: analyst, id: denied}
  - {key: worker, id: tool-user}
providers:
  - {key: model, setting: OPENAI_BASE_URL, id: model-id, url: "%s/v1"}
mcp_servers:
  - {key: tools, id: tools-id, url: "%s/mcp"}
`, gatewayPort, listener.Addr().(*net.TCPAddr).Port, upstream, upstream)
	app := `import asyncio
from ioc_proxy_cli.runtime import agent, post_json

async def send(i, key, expected):
    with agent(key):
        await asyncio.sleep(0)
        parent = f"00-{i:032x}-{i:016x}-01"
        tool = {"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"demo","arguments":{}}}
        setting, payload = ("MCP_SERVER_URL",tool) if i==3 else ("OPENAI_BASE_URL",{"model":"demo","messages":[]})
        status, body = await asyncio.to_thread(post_json, setting, payload, traceparent=parent)
        assert status == expected, (status, body)

async def check():
    await asyncio.gather(send(1,'supervisor',200),send(2,'analyst',403),send(3,'worker',200))

asyncio.run(check())
`
	if os.Getenv("IOC_TEST_PYTHON_FRAMEWORKS") == "1" {
		t.Setenv("LANGSMITH_TRACING", "false")
		t.Setenv("LANGCHAIN_TRACING_V2", "false")
		fixture, err := os.ReadFile("testdata/frameworks.py")
		if err != nil {
			t.Fatal(err)
		}
		app = string(fixture)
	}
	app += `
import os
from ioc_proxy_cli.runtime import connection
manifest = os.environ["IOC_PYTHON_CLIENTS"]
client, _ = connection(manifest,"analyst","OPENAI_BASE_URL",5)
_, other = connection(manifest,"supervisor","OPENAI_BASE_URL",5)
client.request("POST",other+"/chat/completions",b"{}",{"content-type":"application/json","traceparent":"00-11111111111111111111111111111111-aaaaaaaaaaaaaaaa-01"})
assert client.getresponse().status == 403
client.close()
`
	actions := []string{"up", "status", "run"}
	compose := os.Getenv("IOC_TEST_PYTHON_COMPOSE") == "1"
	if compose {
		project := fmt.Sprintf("iocpy%d%d", os.Getpid(), gatewayPort)
		config = strings.Replace(config, fmt.Sprintf("runtime: {type: python, port: %d, command: [python3, app.py]}", gatewayPort),
			"runtime: {type: docker-compose, file: compose.yaml, project: "+project+"}\nworkloads:\n  - {name: shared, service: app}\n  - {name: tools, service: worker}", 1)
		config = strings.Replace(config, "key: supervisor", "workload: shared, key: supervisor", 1)
		config = strings.Replace(config, "key: analyst", "workload: shared, key: analyst", 1)
		config = strings.Replace(config, "key: worker", "workload: tools, key: worker", 1)
		app = strings.Replace(app, ",send(3,'worker',200)", "", 1)
		app = strings.Replace(app, "asyncio.run(check())", `import json, os, time
keys = set(json.load(open(os.environ["IOC_PYTHON_CLIENTS"]))["agents"])
if os.getenv("ROLE") == "worker":
    assert keys == {"worker"}
    asyncio.run(send(3,'worker',200))
    open('/tmp/ready','w').close()
    time.sleep(180)
    raise SystemExit
assert keys == {"analyst", "supervisor"}
asyncio.run(check())`, 1)
		app += "\nopen('/tmp/ready','w').close()\ntime.sleep(180)\n"
		src, err := filepath.Abs("../../../cli/src")
		if err != nil {
			t.Fatal(err)
		}
		write("compose.yaml", fmt.Sprintf(`services:
  app: &base
    image: python:3.12-slim
    pull_policy: never
    command: [python3, /app.py]
    environment: {PYTHONPATH: /cli}
    volumes: ["%s:/cli:ro", "./app.py:/app.py:ro"]
    healthcheck: {test: ["CMD", "test", "-f", "/tmp/ready"], interval: 2s, retries: 8}
  worker:
    <<: *base
    environment: {PYTHONPATH: /cli, ROLE: worker}
`, src))
		actions = []string{"up", "status"}
		t.Cleanup(func() { exec.Command("docker", "network", "rm", project+"_default").Run() })
	}
	write("app.py", app)
	write("ioc.yaml", config)
	cli := func(action string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "ioc-proxy-cli", action, "-f", "ioc.yaml")
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w: %s", action, err, output)
		}
		return nil
	}
	defer func() {
		if err := cli("down"); err != nil {
			t.Error(err)
		}
	}()
	for _, action := range append([]string{"up"}, actions...) {
		if err := cli(action); err != nil {
			t.Fatal(err)
		}
	}
	audits := map[string]string{}
	for range 4 {
		select {
		case r := <-o.records:
			if r.GetMasId() != "test-mas" {
				t.Fatal("wrong MAS")
			}
			audits[r.GetSourceAgentId()+"/"+r.GetTraceId()+"/"+r.GetSpanId()] = r.GetUpstreamInvocation().String()
		case <-time.After(8 * time.Second):
			t.Fatal("missing audit")
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.decisions) != 3 || len(o.calls) != 2 || o.calls["/v1/chat/completions"] != 1 || o.calls["/mcp"] != 1 {
		t.Fatalf("decisions %v upstream %v", o.decisions, o.calls)
	}
	for i, caller := range []string{"caller", "denied", "tool-user"} {
		key := fmt.Sprintf("%s/%032x/%016x", caller, i+1, i+1)
		expected := "UPSTREAM_INVOCATION_STATE_COMPLETED"
		if caller == "denied" {
			expected = "UPSTREAM_INVOCATION_STATE_NOT_CALLED"
		}
		if o.decisions[key] != 1 || audits[key] != expected {
			t.Fatalf("wrong attribution for %s: %v, %v", key, o.decisions, audits)
		}
	}
}
