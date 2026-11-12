// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package testsupport

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type CFClient struct {
	Action req.Action
	Err    error
}

func (c CFClient) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	return c.Action, c.Err
}

func (CFClient) Close() error { return nil }

type CaptureCF struct{ Requests chan cf.Request }

func (c CaptureCF) GetDisposition(_ context.Context, r cf.Request) (req.Action, error) {
	c.Requests <- r
	return req.ActionAllow, nil
}

func (CaptureCF) Close() error { return nil }

type BlockingCFClient struct{ Started chan struct{} }

func (c BlockingCFClient) GetDisposition(ctx context.Context, _ cf.Request) (req.Action, error) {
	select {
	case c.Started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return req.ActionUnspecified, ctx.Err()
}

func (BlockingCFClient) Close() error { return nil }

type Store struct {
	Mu      sync.Mutex
	Records []req.Record
}

func (s *Store) Create(_ context.Context, r req.Record) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.Records = append(s.Records, r)
	return nil
}

type Headers map[string]string

func (h Headers) Get(key string) string { return h[key] }

func (h Headers) Set(key, value string) { h[key] = value }

func (h Headers) Del(key string) { delete(h, key) }

func (h Headers) Values(key string) []string {
	if value, ok := h[key]; ok {
		return []string{value}
	}
	return nil
}

type Callbacks struct{ Result chan int }

func (c Callbacks) Continue() { c.Result <- 0 }

func (c Callbacks) SendLocalReply(status int, _ string) { c.Result <- status }

func (c Callbacks) PeerInfo() envoy.PeerInfo { return ValidPeer() }

func ValidPeer() envoy.PeerInfo {
	return envoy.PeerInfo{CertificateValidated: true, URISANs: []string{"spiffe://test/source"}, UpstreamCluster: "upstream"}
}

type OrderedCallbacks struct {
	Result chan int
	Events chan string
}

func (c OrderedCallbacks) Continue() { c.Result <- 0 }

func (c OrderedCallbacks) PeerInfo() envoy.PeerInfo { return ValidPeer() }

func (c OrderedCallbacks) SendLocalReply(status int, _ string) {
	c.Events <- "reply"
	c.Result <- status
}

type OrderedStore struct{ Events chan string }

func (s OrderedStore) Create(context.Context, req.Record) error {
	s.Events <- "record"
	return nil
}

func RouteConfig() envoy.RouteTable {
	return envoy.RouteTable{Direction: "outbound", Routes: []envoy.Route{{Path: "/v1/chat", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", Protocol: "http", ItemKind: "tool_call", OperatingModel: "black-box", SourceURISAN: "spiffe://test/source", UpstreamCluster: "upstream"}}}
}

type BoundCallbacks struct {
	Callbacks
	Peer envoy.PeerInfo
}

type ChangingPeerCallbacks struct {
	Callbacks
	Reads int
}

func (c *ChangingPeerCallbacks) PeerInfo() envoy.PeerInfo {
	c.Reads++
	peer := ValidPeer()
	if c.Reads > 1 {
		peer.UpstreamCluster = "changed-during-cf"
	}
	return peer
}

func (c BoundCallbacks) PeerInfo() envoy.PeerInfo { return c.Peer }

type FinalCF func(context.Context, cf.Request) (req.Action, error)

func (f FinalCF) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }

func (FinalCF) Close() error { return nil }

// Transport tests isolate mediation from controller admission; activation tests
// exercise the real gate and call the production constructor directly.
type ActiveGate struct{}

func (ActiveGate) Check() error { return nil }

func NewHTTPFilter(cfg envoy.Config, callbacks envoy.Callbacks) *envoy.HTTPFilter {
	if cfg.ActivationGate == nil {
		cfg.ActivationGate = ActiveGate{}
	}
	return envoy.NewHTTPFilter(cfg, callbacks)
}

func (ActiveGate) Checkpoint() (uint64, error) { return 1, nil }

func (ActiveGate) CheckCheckpoint(token uint64) error {
	if token != 1 {
		return errors.New("invalid test admission")
	}
	return nil
}

func (ActiveGate) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "test", Generation: "test", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, nil
}

func WriteSidecarSpec(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sidecar-spec.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func A2ARoutes(t *testing.T) envoy.RouteTable {
	t.Helper()
	routes, err := envoy.ReadRouteTable(WriteSidecarSpec(t, `mediation: {inbound: {routes: [{path: /v1/chat, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: a2a, item_kind: l9_message, operating_model: hosted, upstream_cluster: upstream, allow_insecure_local: true, activity_context: a2a_observe}]}}`), "inbound")
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

type DuplicateTraceHeaders struct{ Headers }

// Payloads below mirror what agntcy/observe (ioa_observe) writes on the wire:
//   - A2A: ioa_observe/sdk/instrumentations/a2a.py puts the carrier in
//     metadata.observe on params, message or the request, whichever has a
//     metadata field first (_set_metadata).
//   - MCP: ioa_observe/sdk/instrumentations/mcp.py writes it into params._meta.
const (
	SDKTrace  = "68b4514f3f3d21f5ea3615099374b0e5"
	SDKSpan   = "e8175960cbbe4aa5"
	SDKParent = "00-" + SDKTrace + "-" + SDKSpan + "-01"
)

// LLM requests (OpenAI-style chat completions) have no body carrier: the Observe
// SDK derives llm.* events from the LLM client span, so the only context the
// proxy can see is the HTTP traceparent. Routes use activity_context "http",
// which must take that header as is and never manufacture one.
func LLMRoutes() envoy.RouteTable {
	routes := RouteConfig()
	routes.Routes[0].Path = "/llm/moderator/v1/chat/completions"
	routes.Routes[0].Protocol = "llm"
	routes.Routes[0].ActivityContext = "http"
	return routes
}

const LLMChatBody = `{"model":"azure/gpt-4o","messages":[{"role":"user","content":"hi"}]}`

func A2ARoutesWithSource() envoy.RouteTable {
	routes := RouteConfig()
	routes.Routes[0].Protocol = "a2a"
	routes.Routes[0].ActivityContext = "a2a_observe"
	return routes
}

func MCPRoutes() envoy.RouteTable {
	routes := RouteConfig()
	routes.Routes[0].Protocol = "mcp"
	routes.Routes[0].ActivityContext = "mcp_observe"
	return routes
}

const SDKEventID = "9fa4c012f9366f27bd0d69bb362fd0e540f789c395bf12cba33549e707a0e3fe"

func WriteActivation(t *testing.T, path string, s runtimegate.State) {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".next", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".next", path); err != nil {
		t.Fatal(err)
	}
}

func AwaitActivationReply(t *testing.T, replies <-chan int) int {
	t.Helper()
	select {
	case code := <-replies:
		return code
	case <-time.After(time.Second):
		t.Fatal("no filter response")
		return 0
	}
}

func (h DuplicateTraceHeaders) Values(key string) []string {
	if key == "traceparent" {
		return []string{h.Get(key), h.Get(key)}
	}
	return h.Headers.Values(key)
}
