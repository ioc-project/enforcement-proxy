// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package invariants_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type cfClient struct {
	action req.Action
	err    error
}

func (c cfClient) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	return c.action, c.err
}

func (cfClient) Close() error { return nil }

type captureCF struct{ requests chan cf.Request }

func (c captureCF) GetDisposition(_ context.Context, r cf.Request) (req.Action, error) {
	c.requests <- r
	return req.ActionAllow, nil
}

func (captureCF) Close() error { return nil }

type blockingCFClient struct{ started chan struct{} }

func (c blockingCFClient) GetDisposition(ctx context.Context, _ cf.Request) (req.Action, error) {
	select {
	case c.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return req.ActionUnspecified, ctx.Err()
}

func (blockingCFClient) Close() error { return nil }

type store struct {
	mu      sync.Mutex
	records []req.Record
}

func (s *store) Create(_ context.Context, r req.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, r)
	return nil
}

type headers map[string]string

func (h headers) Get(key string) string { return h[key] }

func (h headers) Set(key, value string) { h[key] = value }

func (h headers) Del(key string) { delete(h, key) }

func (h headers) Values(key string) []string {
	if value, ok := h[key]; ok {
		return []string{value}
	}
	return nil
}

type callbacks struct{ result chan int }

func (c callbacks) Continue() { c.result <- 0 }

func (c callbacks) SendLocalReply(status int, _ string) { c.result <- status }

func (c callbacks) PeerInfo() envoy.PeerInfo { return validPeer() }

func validPeer() envoy.PeerInfo {
	return envoy.PeerInfo{CertificateValidated: true, URISANs: []string{"spiffe://test/source"}, UpstreamCluster: "upstream"}
}

type orderedCallbacks struct {
	result chan int
	events chan string
}

func (c orderedCallbacks) Continue() { c.result <- 0 }

func (c orderedCallbacks) PeerInfo() envoy.PeerInfo { return validPeer() }

func (c orderedCallbacks) SendLocalReply(status int, _ string) {
	c.events <- "reply"
	c.result <- status
}

type orderedStore struct{ events chan string }

func (s orderedStore) Create(context.Context, req.Record) error {
	s.events <- "record"
	return nil
}

func routeConfig() envoy.RouteTable {
	return envoy.RouteTable{Direction: "outbound", Routes: []envoy.Route{{Path: "/v1/chat", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", Protocol: "http", ItemKind: "tool_call", OperatingModel: "black-box", SourceURISAN: "spiffe://test/source", UpstreamCluster: "upstream"}}}
}

type boundCallbacks struct {
	callbacks
	peer envoy.PeerInfo
}

type changingPeerCallbacks struct {
	callbacks
	reads int
}

func (c *changingPeerCallbacks) PeerInfo() envoy.PeerInfo {
	c.reads++
	peer := validPeer()
	if c.reads > 1 {
		peer.UpstreamCluster = "changed-during-cf"
	}
	return peer
}

func (c boundCallbacks) PeerInfo() envoy.PeerInfo { return c.peer }

type finalCF func(context.Context, cf.Request) (req.Action, error)

func (f finalCF) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }

func (finalCF) Close() error { return nil }

// Transport tests isolate mediation from controller admission; activation tests
// exercise the real gate and call the production constructor directly.
type testActiveGate struct{}

func (testActiveGate) Check() error { return nil }

func newTestHTTPFilter(cfg envoy.Config, callbacks envoy.Callbacks) *envoy.HTTPFilter {
	if cfg.ActivationGate == nil {
		cfg.ActivationGate = testActiveGate{}
	}
	return envoy.NewHTTPFilter(cfg, callbacks)
}

func (testActiveGate) Checkpoint() (uint64, error) { return 1, nil }

func (testActiveGate) CheckCheckpoint(token uint64) error {
	if token != 1 {
		return errors.New("invalid test admission")
	}
	return nil
}

func (testActiveGate) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "test", Generation: "test", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, nil
}

func writeSidecarSpec(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sidecar-spec.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func a2aContextRoutes(t *testing.T) envoy.RouteTable {
	t.Helper()
	routes, err := envoy.ReadRouteTable(writeSidecarSpec(t, `mediation: {inbound: {routes: [{path: /v1/chat, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: a2a, item_kind: l9_message, operating_model: hosted, upstream_cluster: upstream, allow_insecure_local: true, activity_context: a2a_observe}]}}`), "inbound")
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

type duplicateTraceHeaders struct{ headers }

// Payloads below mirror what agntcy/observe (ioa_observe) writes on the wire:
//   - A2A: ioa_observe/sdk/instrumentations/a2a.py puts the carrier in
//     metadata.observe on params, message or the request, whichever has a
//     metadata field first (_set_metadata).
//   - MCP: ioa_observe/sdk/instrumentations/mcp.py writes it into params._meta.
const (
	sdkTrace  = "68b4514f3f3d21f5ea3615099374b0e5"
	sdkSpan   = "e8175960cbbe4aa5"
	sdkParent = "00-" + sdkTrace + "-" + sdkSpan + "-01"
)

// LLM requests (OpenAI-style chat completions) have no body carrier: the Observe
// SDK derives llm.* events from the LLM client span, so the only context the
// proxy can see is the HTTP traceparent. Routes use activity_context "http",
// which must take that header as is and never manufacture one.
func llmRoutes() envoy.RouteTable {
	routes := routeConfig()
	routes.Routes[0].Path = "/llm/moderator/v1/chat/completions"
	routes.Routes[0].Protocol = "llm"
	routes.Routes[0].ActivityContext = "http"
	return routes
}

const llmChatBody = `{"model":"azure/gpt-4o","messages":[{"role":"user","content":"hi"}]}`

func a2aContextRoutes2() envoy.RouteTable {
	routes := routeConfig()
	routes.Routes[0].Protocol = "a2a"
	routes.Routes[0].ActivityContext = "a2a_observe"
	return routes
}

func mcpRoutes() envoy.RouteTable {
	routes := routeConfig()
	routes.Routes[0].Protocol = "mcp"
	routes.Routes[0].ActivityContext = "mcp_observe"
	return routes
}

const sdkEventID = "9fa4c012f9366f27bd0d69bb362fd0e540f789c395bf12cba33549e707a0e3fe"

type publication struct {
	calls   chan activity.Snapshot
	release chan struct{}
}

func (p publication) Publish(ctx context.Context, s activity.Snapshot, parent string) (activity.Reference, error) {
	p.calls <- s
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return activity.Reference{}, ctx.Err()
		}
	}
	return activity.Reference{TraceID: "0123456789abcdef0123456789abcdef", SpanID: "3333333333333333"}, nil
}

func boundaryFilter(t *testing.T, p activity.Publisher, limit int, configure ...func(*envoy.Config)) (*envoy.HTTPFilter, callbacks, captureCF, *store) {
	t.Helper()
	b, err := mediation.NewBoundary(p, 200*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond, 1)
	if err != nil {
		t.Fatal(err)
	}
	routes := routeConfig()
	routes.Routes[0].ActivityProfile = "boundary"
	cb := callbacks{result: make(chan int, 2)}
	client := captureCF{requests: make(chan cf.Request, 2)}
	audit := new(store)
	cfg := envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: audit, FailurePosture: mediation.FailOpen}, MaxBodyBytes: limit, Boundary: b}
	for _, apply := range configure {
		apply(&cfg)
	}
	f := newTestHTTPFilter(cfg, cb)
	t.Cleanup(f.OnDestroy)
	return f, cb, client, audit
}

func TestBoundaryJSONRPCSelectionPassesControlWithoutCFAndMediatesWork(t *testing.T) {
	for _, tc := range []struct {
		name, method, body string
		work               bool
	}{
		{"A2A polling", "POST", `{"jsonrpc":"2.0","method":"GetTask","params":{"id":"task"}}`, false},
		{"MCP initialization", "POST", `{"jsonrpc":"2.0","method":"initialize","params":{}}`, false},
		{"MCP event stream", "GET", "", false},
		{"A2A work", "POST", `{"jsonrpc":"2.0","method":"SendMessage","params":{}}`, true},
		{"MCP work", "POST", `{"jsonrpc":"2.0","method":"tools/call","params":{}}`, true},
		{"A2A case shadow after method", "POST", `{"jsonrpc":"2.0","method":"SendMessage","METHOD":"GetTask","params":{}}`, true},
		{"A2A case shadow before method", "POST", `{"jsonrpc":"2.0","METHOD":"GetTask","method":"SendMessage","params":{}}`, true},
		{"MCP case shadow after method", "POST", `{"jsonrpc":"2.0","method":"tools/call","METHOD":"initialize","params":{}}`, true},
		{"MCP case shadow before method", "POST", `{"jsonrpc":"2.0","METHOD":"initialize","method":"tools/call","params":{}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := publication{calls: make(chan activity.Snapshot, 1)}
			f, cb, client, _ := boundaryFilter(t, p, 200, func(cfg *envoy.Config) {
				raw, _ := json.Marshal(cfg.Routes.Routes[0])
				var route map[string]interface{}
				_ = json.Unmarshal(raw, &route)
				route["jsonrpc_methods"] = []string{"SendMessage", "tools/call"}
				raw, _ = json.Marshal(route)
				_ = json.Unmarshal(raw, &cfg.Routes.Routes[0])
			})
			status := f.DecodeHeaders(headers{":path": "/v1/chat", ":method": tc.method, "content-type": "application/json"}, tc.body == "")
			if tc.body != "" {
				status = f.DecodeData([]byte(tc.body), true)
			}
			if !tc.work {
				if status != envoy.Continue {
					t.Fatalf("control traffic blocked: status=%v", status)
				}
				f.OnStreamComplete()
				if len(p.calls) != 0 || len(client.requests) != 0 {
					t.Fatal("control traffic published/submitted to CF")
				}
				return
			}
			if status != envoy.Running {
				t.Fatalf("work bypassed mediation: %v", status)
			}
			select {
			case <-cb.result:
			case <-time.After(time.Second):
				t.Fatal("work not mediated")
			}
			if len(p.calls) != 1 || len(client.requests) != 1 {
				t.Fatal("work publication/CF missing")
			}
		})
	}
}

func TestBoundaryInvalidContextRetainsAuditableRejection(t *testing.T) {
	p := publication{calls: make(chan activity.Snapshot, 1)}
	f, cb, client, audit := boundaryFilter(t, p, 100)
	h := headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", "traceparent": "invalid"}
	f.DecodeHeaders(h, false)
	code := <-cb.result
	f.OnStreamComplete()
	if len(audit.records) != 1 {
		t.Fatalf("missing rejection record: %+v", audit.records)
	}
	record := audit.records[0]
	if code != 400 || record.TraceID == "" || record.SpanID != "" || h["traceparent"] != "invalid" || len(p.calls) != 0 || len(client.requests) != 0 {
		t.Fatalf("unauditable or fabricated rejection: %+v", record)
	}
}

func TestBoundaryDoesNotExtendMainDecisionDeadline(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	f, _, _, _ := boundaryFilter(t, publication{calls: make(chan activity.Snapshot, 1)}, 100, func(cfg *envoy.Config) { cfg.DecisionTimeout = 20 * time.Millisecond })
	limit := time.Now().Add(20 * time.Millisecond)
	f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json"}, false)
	var event struct {
		Deadline time.Time `json:"decision_deadline"`
	}
	if err := json.Unmarshal(output.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	if event.Deadline.IsZero() || event.Deadline.After(limit.Add(5*time.Millisecond)) {
		t.Fatal("boundary extended the decision deadline from main")
	}
}

func (h duplicateTraceHeaders) Values(key string) []string {
	if key == "traceparent" {
		return []string{h.Get(key), h.Get(key)}
	}
	return h.headers.Values(key)
}

func TestBoundaryActiveSpanBridgeLinksPublishedChildWithoutCarrier(t *testing.T) {
	received := make(chan *collector.ExportTraceServiceRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		message := &collector.ExportTraceServiceRequest{}
		if err := proto.Unmarshal(raw, message); err != nil {
			t.Error(err)
		}
		received <- message
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()
	producer, err := activity.New(activity.Config{Endpoint: server.URL + "/v1/traces", AllowInsecure: true, ServiceName: "boundary", MaxConcurrent: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	f, cb, client, audit := boundaryFilter(t, producer, 100, func(cfg *envoy.Config) { cfg.ActiveSpanBridge = true })
	h := headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", envoy.ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", envoy.ActiveSpanIDHeader: "2222222222222222"}
	f.DecodeHeaders(h, false)
	f.DecodeData([]byte(`{"ask":"hello"}`), true)
	if got := <-cb.result; got != 0 {
		t.Fatalf("boundary denied: %d", got)
	}
	span := (<-received).ResourceSpans[0].ScopeSpans[0].Spans[0]
	r := <-client.requests
	if r.TraceID != "0123456789abcdef0123456789abcdef" || hex.EncodeToString(span.ParentSpanId) != "2222222222222222" || hex.EncodeToString(span.SpanId) != r.SpanID || r.SpanID == "2222222222222222" {
		t.Fatalf("boundary parent/child reference split: %+v %v", r, span)
	}
	if h.Get("traceparent") != "" || h.Get(envoy.ActiveTraceIDHeader) != "" || h.Get(envoy.ActiveSpanIDHeader) != "" {
		t.Fatalf("boundary fabricated or leaked carrier: %v", h)
	}
	if span.Flags&1 != 1 {
		t.Fatal("required boundary evidence not sampled independently")
	}
	f.OnDestroy()
	if len(audit.records) != 1 || audit.records[0].BoundaryEvidence["transport_traceparent"] != "" {
		t.Fatal("invented transport parent carrier")
	}
}

type lateDisposition struct{ started, release chan struct{} }

func (c lateDisposition) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	close(c.started)
	<-c.release
	return req.ActionBlock, nil
}

func (lateDisposition) Close() error { return nil }

func TestBoundaryHeaderLogUsesEffectiveHoldDeadline(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	f, _, _, _ := boundaryFilter(t, publication{calls: make(chan activity.Snapshot, 1)}, 100)
	want := time.UnixMilli(time.Now().Add(200 * time.Millisecond).UnixMilli())
	f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", "x-ioc-decision-deadline-ms": strconv.FormatInt(want.UnixMilli(), 10)}, false)
	f.OnDestroy()
	var event struct {
		Stage    string    `json:"stage"`
		Deadline time.Time `json:"decision_deadline"`
	}
	if err := json.Unmarshal(output.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	if event.Stage != "headers.received" || !event.Deadline.Equal(want) {
		t.Fatalf("logged deadline=%s, effective boundary deadline=%s", event.Deadline, want)
	}
}
