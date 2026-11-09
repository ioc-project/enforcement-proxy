// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func a2aContextRoutes(t *testing.T) RouteTable {
	t.Helper()
	routes, err := ReadRouteTable(writeSidecarSpec(t, `mediation: {inbound: {routes: [{path: /v1/chat, mas_id: mas, source_agent_id: source, destination_agent_id: destination, protocol: a2a, item_kind: l9_message, operating_model: hosted, upstream_cluster: upstream, allow_insecure_local: true, activity_context: a2a_observe}]}}`), "inbound")
	if err != nil {
		t.Fatal(err)
	}
	return routes
}
func TestA2AObservePayloadControlsCFReference(t *testing.T) {
	const parent = "00-0123456789abcdef0123456789abcdef-1111111111111111-00"
	body := []byte(fmt.Sprintf(`{"message":{"messageId":"synthetic","parts":[{"text":"safe"}],"metadata":{"observe":{"traceparent":%q}}}}`, parent))
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	f := newTestHTTPFilter(Config{Routes: a2aContextRoutes(t), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
	defer f.OnDestroy()
	h := headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01", "content-type": "application/json"}
	f.DecodeHeaders(h, false)
	f.DecodeData(body[:25], false)
	f.DecodeData(body[25:], true)
	select {
	case status := <-cb.result:
		if status != 0 {
			t.Fatalf("status %d", status)
		}
	case <-time.After(time.Second):
		t.Fatal("no decision")
	}
	r := <-client.requests
	if r.SpanID != "1111111111111111" || r.TraceID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("wrong CF reference: %+v", r)
	}
	if h["traceparent"] != "00-0123456789abcdef0123456789abcdef-2222222222222222-01" {
		t.Fatal("HTTP carrier rewritten")
	}
}
func TestA2AInvalidPayloadNeverFallsBackOrFailsOpen(t *testing.T) {
	for _, body := range []string{`{}`, `{"message":{"metadata":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}`, `{"message":{"metadata":{"observe":{"traceparent":7}}}}`, `{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-0000000000000000-01"}}}}`, `{"message":{"metadata":{"observe":{"traceparent":"bad","traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`, `{"message":null}`, `{"message":{"metadata":{"observe":[]}}}`} {
		t.Run(body, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := newTestHTTPFilter(Config{Routes: a2aContextRoutes(t), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
			f.DecodeData([]byte(body), true)
			if <-cb.result != 403 || len(client.requests) != 0 {
				t.Fatal("invalid payload reached CF or forwarding")
			}
		})
	}
}

func TestA2AObserveSampledRandomFlag(t *testing.T) {
	_, err := a2aActivity([]byte(`{"message":{"metadata":{"observe":{"traceparent":"00-68b4514f3f3d21f5ea3615099374b0e5-e8175960cbbe4aa5-03"}}}}`), false)
	if err != nil {
		t.Fatal(err)
	}
}

func TestA2AObservePathIsCaseSensitive(t *testing.T) {
	_, err := a2aActivity([]byte(`{"Message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`), false)
	if err == nil {
		t.Fatal("non-A2A field shape accepted")
	}
}

func TestTruncatedA2AContextNeverReachesCF(t *testing.T) {
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	f := newTestHTTPFilter(Config{Routes: a2aContextRoutes(t), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 32}, cb)
	defer f.OnDestroy()
	f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
	f.DecodeData([]byte(`{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`), true)
	select {
	case status := <-cb.result:
		if status != 403 || len(client.requests) != 0 {
			t.Fatal("truncated reference reached CF or forwarding")
		}
	case <-time.After(time.Second):
		t.Fatal("no rejection")
	}
}

func TestConcurrentA2ACallsKeepTheirOwnPayloadSpan(t *testing.T) {
	routes := a2aContextRoutes(t)
	for _, span := range []string{"1111111111111111", "2222222222222222", "3333333333333333", "4444444444444444"} {
		t.Run(span, func(t *testing.T) {
			t.Parallel()
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-aaaaaaaaaaaaaaaa-01"}, false)
			f.DecodeData([]byte(fmt.Sprintf(`{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-%s-01"}}}}`, span)), true)
			select {
			case status := <-cb.result:
				if status != 0 {
					t.Fatalf("status %d", status)
				}
			case <-time.After(time.Second):
				t.Fatal("no decision")
			}
			if request := <-client.requests; request.SpanID != span {
				t.Fatalf("another call's reference: %s", request.SpanID)
			}
		})
	}
}

func TestMCPObservePayloadReferenceAndNoHeaderGeneration(t *testing.T) {
	for _, transport := range []string{"", "00-0123456789abcdef0123456789abcdef-2222222222222222-01"} {
		routes := routeConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
		h := headers{":path": "/v1/chat"}
		if transport != "" {
			h["traceparent"] = transport
		}
		f.DecodeHeaders(h, false)
		f.DecodeData([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"synthetic","_meta":{"traceparent":"00-00111111111111111111111111111111-00123456789abcde-03"}}}`), true)
		select {
		case status := <-cb.result:
			if status != 0 {
				t.Fatalf("status %d", status)
			}
		case <-time.After(time.Second):
			t.Fatal("no decision")
		}
		request := <-client.requests
		if request.TraceID != "00111111111111111111111111111111" || request.SpanID != "00123456789abcde" {
			t.Fatalf("wrong reference: %+v", request)
		}
		if h["traceparent"] != transport {
			t.Fatal("HTTP carrier manufactured or changed")
		}
		f.OnDestroy()
	}
}
func TestMCPObserveInvalidContextCannotFallbackOrFailOpen(t *testing.T) {
	for _, body := range []string{`{"method":"tools/call","params":{"name":"x"}}`, `{"method":"tools/list","params":{"_meta":{"traceparent":"bad"}}}`, `{"method":"tools/call","params":{"_meta":{"traceparent":7}}}`, `{"method":"tools/list","params":{"_meta":[]}}`, `{"method":"tools/call","params":{"_meta":{"traceparent":"bad","traceparent":"00-00111111111111111111111111111111-00123456789abcde-01"}}}`} {
		routes := routeConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		saved := &store{}
		f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: saved, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
		f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
		f.DecodeData([]byte(body), true)
		if <-cb.result != 403 || len(client.requests) != 0 {
			t.Fatalf("invalid MCP context admitted: %s", body)
		}
		f.OnDestroy()
		if len(saved.records) != 1 || saved.records[0].TraceID != "0123456789abcdef0123456789abcdef" || saved.records[0].SpanID != "2222222222222222" {
			t.Fatal("rejection lost diagnostic HTTP reference")
		}
	}
}
func TestMCPControlUsesOnlyExistingHeaderWithoutMetadata(t *testing.T) {
	for _, body := range []string{"", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`} {
		routes := routeConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
		f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
		f.DecodeData([]byte(body), true)
		if <-cb.result != 0 {
			t.Fatal("control with valid existing header rejected")
		}
		request := <-client.requests
		if request.SpanID != "2222222222222222" {
			t.Fatal("control header not selected")
		}
		f.OnDestroy()
	}
}
func TestObserveModesNeverGenerateMissingHTTPContext(t *testing.T) {
	for _, mode := range []string{"a2a_observe", "mcp_observe", "http"} {
		routes := routeConfig()
		routes.Routes[0].ActivityContext = mode
		if mode == "a2a_observe" {
			routes = a2aContextRoutes(t)
		}
		if mode == "mcp_observe" {
			routes.Routes[0].Protocol = "mcp"
		}
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
		h := headers{":path": "/v1/chat"}
		f.DecodeHeaders(h, true)
		if <-cb.result != 403 || len(client.requests) != 0 || h["traceparent"] != "" {
			t.Fatalf("mode %s manufactured context or admitted missing reference", mode)
		}
		f.OnDestroy()
	}
}

func TestActiveSpanBridgeCorrelatesWithoutInventingCarrier(t *testing.T) {
	for _, parent := range []string{"", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-00", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", "invalid"} {
		t.Run(parent, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			cfg := Config{ActiveSpanBridge: true, Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 100}
			cfg.Routes.Routes[0].ActivityContext = "http"
			f := newTestHTTPFilter(cfg, cb)
			defer f.OnDestroy()
			h := headers{":path": "/v1/chat", "x-ioc-active-trace-id": "0123456789abcdef0123456789abcdef", "x-ioc-active-span-id": "2222222222222222", "tracestate": "vendor=value"}
			if parent != "" {
				h["traceparent"] = parent
			}
			f.DecodeHeaders(h, true)
			select {
			case got := <-cb.result:
				if h.Get("traceparent") != parent || h.Get(ActiveTraceIDHeader) != "" || h.Get(ActiveSpanIDHeader) != "" || h.Get("tracestate") != "vendor=value" {
					t.Fatalf("leaked, replaced or fabricated carrier: %v", h)
				}
				if parent == "invalid" {
					if got != 403 || len(client.requests) != 0 {
						t.Fatal("malformed original replaced")
					}
					return
				}
				if got != 0 {
					t.Fatalf("unexpected denial %d", got)
				}
			case <-time.After(time.Second):
				t.Fatal("no decision")
			}
			r := <-client.requests
			wantTrace, wantSpan := "0123456789abcdef0123456789abcdef", "2222222222222222"
			if parent != "" {
				wantTrace, wantSpan = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"
			}
			if r.TraceID != wantTrace || r.SpanID != wantSpan {
				t.Fatalf("reference %+v", r)
			}
			if h.Get("traceparent") != parent || h.Get("x-ioc-active-trace-id") != "" || h.Get("x-ioc-active-span-id") != "" {
				t.Fatalf("leaked or fabricated carrier %v", h)
			}
		})
	}
}

func TestActiveSpanBridgeStripsUnmatchedHeaders(t *testing.T) {
	h := headers{":path": "/unmatched", "x-ioc-active-trace-id": "spoof", "x-ioc-active-span-id": "spoof"}
	f := newTestHTTPFilter(Config{Routes: routeConfig()}, callbacks{})
	defer f.OnDestroy()
	if f.DecodeHeaders(h, true) != Continue || h.Get("x-ioc-active-trace-id") != "" || h.Get("x-ioc-active-span-id") != "" {
		t.Fatalf("internal header leaked %v", h)
	}
}

func TestActiveSpanBridgeMissingContextCannotFailOpen(t *testing.T) {
	for _, ids := range [][2]string{{"", ""}, {"00000000000000000000000000000000", "2222222222222222"}, {"0123456789abcdef0123456789abcdef", "spoof"}} {
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		f := newTestHTTPFilter(Config{ActiveSpanBridge: true, Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}}, cb)
		h := headers{":path": "/v1/chat", ActiveTraceIDHeader: ids[0], ActiveSpanIDHeader: ids[1]}
		f.DecodeHeaders(h, true)
		if got := <-cb.result; got != 403 || len(client.requests) != 0 || h.Get("traceparent") != "" {
			t.Fatalf("missing bridge bypassed or invented context: %d %v", got, h)
		}
		f.OnDestroy()
	}
}

func TestUnconfiguredBridgeHeadersCannotSupplyHTTPActivity(t *testing.T) {
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	routes := routeConfig()
	routes.Routes[0].ActivityContext = "http"
	f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}}, cb)
	defer f.OnDestroy()
	h := headers{":path": "/v1/chat", ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", ActiveSpanIDHeader: "2222222222222222"}
	f.DecodeHeaders(h, true)
	if got := <-cb.result; got != 403 || len(client.requests) != 0 || h.Get(ActiveTraceIDHeader) != "" || h.Get(ActiveSpanIDHeader) != "" {
		t.Fatalf("spoofed bridge trusted or leaked: %d %v", got, h)
	}
}

type duplicateTraceHeaders struct{ headers }

func (h duplicateTraceHeaders) Values(key string) []string {
	if key == "traceparent" {
		return []string{h.Get(key), h.Get(key)}
	}
	return h.headers.Values(key)
}

func TestActiveSpanBridgeDoesNotRepairEmptyOrDuplicateOriginalCarrier(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		routes := routeConfig()
		routes.Routes[0].ActivityContext = "http"
		f := newTestHTTPFilter(Config{ActiveSpanBridge: true, Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}}, cb)
		h := headers{":path": "/v1/chat", "traceparent": "", ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", ActiveSpanIDHeader: "2222222222222222"}
		var request HeaderMap = h
		if duplicate {
			h["traceparent"] = "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01"
			request = duplicateTraceHeaders{h}
		}
		f.DecodeHeaders(request, true)
		if got := <-cb.result; got != 403 || len(client.requests) != 0 {
			t.Fatalf("invalid original replaced by active context: %d", got)
		}
		f.OnDestroy()
	}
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
	f, cb, client := boundaryFilter(t, producer, 100)
	f.cfg.ActiveSpanBridge = true
	h := headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", ActiveSpanIDHeader: "2222222222222222"}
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
	if h.Get("traceparent") != "" || h.Get(ActiveTraceIDHeader) != "" || h.Get(ActiveSpanIDHeader) != "" {
		t.Fatalf("boundary fabricated or leaked carrier: %v", h)
	}
	if span.Flags&1 != 1 {
		t.Fatal("required boundary evidence not sampled independently")
	}
	if f.transportParent != "" {
		t.Fatal("invented transport parent carrier")
	}
}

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

func TestA2AReferenceAcceptsSDKPayloads(t *testing.T) {
	observe := `{"traceparent":"` + sdkParent + `","baggage":"execution.` + sdkParent + `=sess","session_id":"sess","last_agent_span_id":"1","last_agent_trace_id":"2","last_agent_name":"planner","agent_sequence":2,"fork_id":"fork-1"}`
	for name, body := range map[string]string{
		"rest SendMessageRequest (message.metadata)":     `{"message":{"messageId":"m1","role":"ROLE_USER","parts":[{"text":"hi"}],"metadata":{"observe":` + observe + `}}}`,
		"legacy JSON-RPC message/send (params.metadata)": `{"jsonrpc":"2.0","id":"1","method":"message/send","params":{"message":{"messageId":"m1","role":"user","parts":[{"kind":"text","text":"hi"}]},"metadata":{"observe":` + observe + `}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := a2aActivity([]byte(body), false)
			if err != nil {
				t.Fatal(err)
			}
			want := observeActivity{TraceID: sdkTrace, SpanID: sdkSpan, MessageID: "m1", ForkID: "fork-1", SessionID: "sess"}
			if got != want {
				t.Fatalf("got %+v want %+v", got, want)
			}
		})
	}
}

func TestA2AActivityCorrelationIDsAreOptionalAndValidated(t *testing.T) {
	body := func(message, observe string) []byte {
		return []byte(`{"message":{` + message + `"metadata":{"observe":{"traceparent":"` + sdkParent + `"` + observe + `}}}}`)
	}
	got, err := a2aActivity(body("", ""), false)
	if err != nil || got.MessageID != "" || got.ForkID != "" || got.extra() != nil {
		t.Fatalf("absent IDs: %+v %v", got, err)
	}
	got, err = a2aActivity(body(`"messageId":"",`, `,"fork_id":null`), false)
	if err != nil || got.MessageID != "" || got.ForkID != "" {
		t.Fatalf("empty/null IDs: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{
		"non-string message id": body(`"messageId":7,`, ""),
		"control in message id": body(`"messageId":"a\nb",`, ""),
		"oversized fork id":     body("", `,"fork_id":"`+strings.Repeat("x", cf.MaxCorrelationIDLen+1)+`"`),
		"non-string fork id":    body("", `,"fork_id":{}`),
	} {
		if _, err := a2aActivity(b, false); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestA2AActivityAcceptsUnsampledContext(t *testing.T) {
	got, err := a2aActivity([]byte(`{"message":{"metadata":{"observe":{"traceparent":"00-`+sdkTrace+`-`+sdkSpan+`-00"}}}}`), false)
	if err != nil || got.TraceID != sdkTrace || got.SpanID != sdkSpan {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestA2AReferenceRejectsConflictingCarriers(t *testing.T) {
	other := "00-" + sdkTrace + "-1111111111111111-01"
	carrier := func(p string) string { return `{"observe":{"traceparent":"` + p + `"}}` }
	body := func(message, params string) []byte {
		return []byte(`{"message":{"metadata":` + carrier(message) + `},"params":{"metadata":` + carrier(params) + `}}`)
	}
	if _, err := a2aActivity(body(sdkParent, other), false); err == nil {
		t.Fatal("conflicting carriers accepted")
	}
	if got, err := a2aActivity(body(sdkParent, sdkParent), false); err != nil || got.SpanID != sdkSpan {
		t.Fatalf("identical carriers rejected: %v", err)
	}
	if _, err := a2aActivity(body(sdkParent, "bad"), false); err == nil {
		t.Fatal("invalid second carrier ignored")
	}
}

// LLM requests (OpenAI-style chat completions) have no body carrier: the Observe
// SDK derives llm.* events from the LLM client span, so the only context the
// proxy can see is the HTTP traceparent. Routes use activity_context "http",
// which must take that header as is and never manufacture one.
func llmRoutes() RouteTable {
	routes := routeConfig()
	routes.Routes[0].Path = "/llm/moderator/v1/chat/completions"
	routes.Routes[0].Protocol = "llm"
	routes.Routes[0].ActivityContext = "http"
	return routes
}

const llmChatBody = `{"model":"azure/gpt-4o","messages":[{"role":"user","content":"hi"}]}`

func TestLLMRouteUsesHTTPTraceparentWithoutRewriting(t *testing.T) {
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	f := newTestHTTPFilter(Config{Routes: llmRoutes(), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
	defer f.OnDestroy()
	h := headers{":path": "/llm/moderator/v1/chat/completions", "traceparent": sdkParent, "content-type": "application/json"}
	f.DecodeHeaders(h, false)
	f.DecodeData([]byte(llmChatBody), true)
	if status := <-cb.result; status != 0 {
		t.Fatalf("status %d", status)
	}
	if r := <-client.requests; r.TraceID != sdkTrace || r.SpanID != sdkSpan {
		t.Fatalf("wrong reference: %+v", r)
	}
	if h["traceparent"] != sdkParent {
		t.Fatal("HTTP carrier rewritten")
	}
}

func TestLLMRouteRequiresHTTPActivityContext(t *testing.T) {
	spec := func(mode string) string {
		return `mediation: {outbound: {routes: [{path: /llm/v1/chat/completions, mas_id: mas, source_agent_id: source, destination_agent_id: llm, protocol: llm, item_kind: tool_call, operating_model: hosted, upstream_cluster: upstream, allow_insecure_local: true` + mode + `}]}}`
	}
	// a2a_observe and mcp_observe are already rejected by their own protocol checks.
	_, err := ReadRouteTable(writeSidecarSpec(t, spec("")), "outbound")
	if err == nil || !strings.Contains(err.Error(), "llm routes require activity_context http") {
		t.Fatalf("llm route accepted or rejected for another reason: %v", err)
	}
	if _, err := ReadRouteTable(writeSidecarSpec(t, spec(", activity_context: http")), "outbound"); err != nil {
		t.Fatal(err)
	}
}

func TestLLMRouteWithoutTraceparentIsRejected(t *testing.T) {
	for name, tp := range map[string]string{"missing": "", "invalid": "not-a-traceparent"} {
		t.Run(name, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := newTestHTTPFilter(Config{Routes: llmRoutes(), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			h := headers{":path": "/llm/moderator/v1/chat/completions"}
			if tp != "" {
				h["traceparent"] = tp
			}
			f.DecodeHeaders(h, false)
			f.DecodeData([]byte(llmChatBody), true)
			if <-cb.result != 403 || len(client.requests) != 0 {
				t.Fatal("LLM call without a valid trace context was admitted")
			}
			if h["traceparent"] != tp {
				t.Fatal("trace context manufactured")
			}
		})
	}
}

func TestMCPReferenceAcceptsSDKPayloads(t *testing.T) {
	meta := `{"traceparent":"` + sdkParent + `","baggage":"k=v","session.id":"sess","source_agent":"planner","target_agent":"mcp://math-server","agent_sequence":2,"fork_id":"fork-1"}`
	for name, tc := range map[string]struct {
		body string
		want observeActivity
	}{
		"tools/call numeric id": {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add","arguments":{"a":1},"_meta":` + meta + `}}`, observeActivity{sdkTrace, sdkSpan, "1", "fork-1", "sess", ""}},
		"tools/list string id":  {`{"jsonrpc":"2.0","id":"req-1","method":"tools/list","params":{"_meta":` + meta + `}}`, observeActivity{sdkTrace, sdkSpan, "req-1", "fork-1", "sess", ""}},
		"unsampled flags":       {`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add","_meta":{"traceparent":"00-` + sdkTrace + `-` + sdkSpan + `-00"}}}`, observeActivity{sdkTrace, sdkSpan, "2", "", "", ""}},
		"notification no id":    {`{"jsonrpc":"2.0","method":"notifications/initialized","params":{"_meta":{"traceparent":"` + sdkParent + `"}}}`, observeActivity{sdkTrace, sdkSpan, "", "", "", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := mcpActivity([]byte(tc.body), false, "", "")
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestMCPActivityControlKeepsHTTPReferenceAndRequestID(t *testing.T) {
	got, err := mcpActivity([]byte(`{"jsonrpc":"2.0","id":9,"method":"tools/list","params":{}}`), false, sdkTrace, sdkSpan)
	if err != nil || got != (observeActivity{sdkTrace, sdkSpan, "9", "", "", ""}) {
		t.Fatalf("got %+v %v", got, err)
	}
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":{},"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":true,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `","fork_id":7}}}`,
	} {
		if _, err := mcpActivity([]byte(body), false, sdkTrace, sdkSpan); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

func TestObserveCorrelationReachesCFAsRegisteredExtra(t *testing.T) {
	observe := `{"traceparent":"` + sdkParent + `","fork_id":"fork-1","event.id":"` + sdkEventID + `"}`
	for name, tc := range map[string]struct {
		route func() RouteTable
		body  string
		want  map[string]string
	}{
		"a2a": {a2aContextRoutes2, `{"message":{"messageId":"m1","metadata":{"observe":` + observe + `}}}`, map[string]string{cf.KeyObserveMessageID: "m1", cf.KeyObserveForkID: "fork-1", cf.KeyObserveEventID: sdkEventID}},
		"mcp": {mcpRoutes, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `","event.id":"` + sdkEventID + `"}}}`, map[string]string{cf.KeyObserveMessageID: "4", cf.KeyObserveEventID: sdkEventID}},
	} {
		t.Run(name, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := newTestHTTPFilter(Config{Routes: tc.route(), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
			f.DecodeData([]byte(tc.body), true)
			if status := <-cb.result; status != 0 {
				t.Fatalf("status %d", status)
			}
			r := <-client.requests
			for key, value := range tc.want {
				if r.Extra[key] != value {
					t.Fatalf("extra %s = %q want %q (%v)", key, r.Extra[key], value, r.Extra)
				}
			}
			for key := range r.Extra {
				if strings.HasPrefix(key, "ioc.observe.") && tc.want[key] == "" {
					t.Fatalf("unexpected key %s", key)
				}
			}
		})
	}
}

func a2aContextRoutes2() RouteTable {
	routes := routeConfig()
	routes.Routes[0].Protocol = "a2a"
	routes.Routes[0].ActivityContext = "a2a_observe"
	return routes
}

func mcpRoutes() RouteTable {
	routes := routeConfig()
	routes.Routes[0].Protocol = "mcp"
	routes.Routes[0].ActivityContext = "mcp_observe"
	return routes
}

func TestSessionIDIsOptionalValidatedAndReachesCF(t *testing.T) {
	a2a := func(observe string) []byte {
		return []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `"` + observe + `}}}}`)
	}
	mcp := func(meta string) []byte {
		return []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `"` + meta + `}}}`)
	}
	got, err := a2aActivity(a2a(`,"session_id":"sess-1"`), false)
	if err != nil || got.SessionID != "sess-1" || got.extra()[cf.KeyObserveSessionID] != "sess-1" {
		t.Fatalf("a2a session: %+v %v", got, err)
	}
	got, err = mcpActivity(mcp(`,"session.id":"sess-2"`), false, "", "")
	if err != nil || got.SessionID != "sess-2" || got.extra()[cf.KeyObserveSessionID] != "sess-2" {
		t.Fatalf("mcp session: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{"a2a absent": a2a(""), "a2a null": a2a(`,"session_id":null`), "a2a empty": a2a(`,"session_id":""`)} {
		if got, err := a2aActivity(b, false); err != nil || got.SessionID != "" {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	for name, b := range map[string][]byte{
		"a2a non-string": a2a(`,"session_id":7`),
		"a2a control":    a2a(`,"session_id":"a\nb"`),
		"a2a oversized":  a2a(`,"session_id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`),
	} {
		if _, err := a2aActivity(b, false); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	for name, b := range map[string][]byte{"mcp non-string": mcp(`,"session.id":{}`), "mcp oversized": mcp(`,"session.id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`)} {
		if _, err := mcpActivity(b, false, "", ""); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	// Two carriers must agree on the session as well.
	both := []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `","session_id":"a"}}},"params":{"message":{"messageId":"m1"},"metadata":{"observe":{"traceparent":"` + sdkParent + `","session_id":"b"}}}}`)
	if _, err := a2aActivity(both, false); err == nil {
		t.Fatal("conflicting sessions accepted")
	}
}

const sdkEventID = "9fa4c012f9366f27bd0d69bb362fd0e540f789c395bf12cba33549e707a0e3fe"

func TestEventIDIsOptionalValidatedAndReachesCF(t *testing.T) {
	a2a := func(observe string) []byte {
		return []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `"` + observe + `}}}}`)
	}
	mcp := func(meta string) []byte {
		return []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `"` + meta + `}}}`)
	}
	got, err := a2aActivity(a2a(`,"event.id":"`+sdkEventID+`"`), false)
	if err != nil || got.EventID != sdkEventID || got.extra()[cf.KeyObserveEventID] != sdkEventID {
		t.Fatalf("a2a event: %+v %v", got, err)
	}
	got, err = mcpActivity(mcp(`,"event.id":"`+sdkEventID+`"`), false, "", "")
	if err != nil || got.EventID != sdkEventID || got.extra()[cf.KeyObserveEventID] != sdkEventID {
		t.Fatalf("mcp event: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{"a2a absent": a2a(""), "a2a null": a2a(`,"event.id":null`), "a2a empty": a2a(`,"event.id":""`)} {
		got, err := a2aActivity(b, false)
		if _, present := got.extra()[cf.KeyObserveEventID]; err != nil || got.EventID != "" || present {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	for name, b := range map[string][]byte{"mcp absent": mcp(""), "mcp null": mcp(`,"event.id":null`)} {
		got, err := mcpActivity(b, false, "", "")
		if _, present := got.extra()[cf.KeyObserveEventID]; err != nil || got.EventID != "" || present {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	for name, b := range map[string][]byte{
		"a2a non-string": a2a(`,"event.id":7`),
		"a2a control":    a2a(`,"event.id":"a\nb"`),
		"a2a oversized":  a2a(`,"event.id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`),
	} {
		if _, err := a2aActivity(b, false); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	for name, b := range map[string][]byte{"mcp non-string": mcp(`,"event.id":{}`), "mcp oversized": mcp(`,"event.id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`)} {
		if _, err := mcpActivity(b, false, "", ""); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	// Two carriers must agree on the event as well.
	both := []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `","event.id":"a"}}},"params":{"message":{"messageId":"m1"},"metadata":{"observe":{"traceparent":"` + sdkParent + `","event.id":"b"}}}}`)
	if _, err := a2aActivity(both, false); err == nil {
		t.Fatal("conflicting events accepted")
	}
}

func TestExternalJSONRPCPollingDoesNotAuthorizeAgain(t *testing.T) {
	for _, method := range []string{"GetTask", "SendMessage"} {
		t.Run(method, func(t *testing.T) {
			routes := routeConfig()
			routes.Routes[0].ActivityProfile = "external"
			routes.Routes[0].JSONRPCMethods = []string{"SendMessage"}
			if err := routes.Validate(); err != nil {
				t.Fatal(err)
			}
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 200}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
			status := f.DecodeData([]byte(`{"jsonrpc":"2.0","method":"`+method+`","params":{}}`), true)
			if method == "GetTask" {
				if status != Continue || len(client.requests) != 0 {
					t.Fatal("polling was mediated")
				}
				return
			}
			if status != Running {
				t.Fatal("work bypassed mediation")
			}
			select {
			case <-cb.result:
			case <-time.After(time.Second):
				t.Fatal("missing decision")
			}
			request := <-client.requests
			if request.SpanID != "2222222222222222" {
				t.Fatal("external activity was replaced")
			}
		})
	}
}
