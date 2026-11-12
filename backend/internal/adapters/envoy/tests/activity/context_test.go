// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activity_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestA2AObservePayloadControlsCFReference(t *testing.T) {
	const parent = "00-0123456789abcdef0123456789abcdef-1111111111111111-00"
	body := []byte(fmt.Sprintf(`{"message":{"messageId":"synthetic","parts":[{"text":"safe"}],"metadata":{"observe":{"traceparent":%q}}}}`, parent))
	client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.A2ARoutes(t), Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 65536}, cb)
	defer f.OnDestroy()
	h := support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01", "content-type": "application/json"}
	f.DecodeHeaders(h, false)
	f.DecodeData(body[:25], false)
	f.DecodeData(body[25:], true)
	select {
	case status := <-cb.Result:
		if status != 0 {
			t.Fatalf("status %d", status)
		}
	case <-time.After(time.Second):
		t.Fatal("no decision")
	}
	r := <-client.Requests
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
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: support.A2ARoutes(t), Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
			f.DecodeData([]byte(body), true)
			if <-cb.Result != 403 || len(client.Requests) != 0 {
				t.Fatal("invalid payload reached CF or forwarding")
			}
		})
	}
}

func TestTruncatedA2AContextNeverReachesCF(t *testing.T) {
	client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.A2ARoutes(t), Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 32}, cb)
	defer f.OnDestroy()
	f.DecodeHeaders(support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
	f.DecodeData([]byte(`{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`), true)
	select {
	case status := <-cb.Result:
		if status != 403 || len(client.Requests) != 0 {
			t.Fatal("truncated reference reached CF or forwarding")
		}
	case <-time.After(time.Second):
		t.Fatal("no rejection")
	}
}

func TestConcurrentA2ACallsKeepTheirOwnPayloadSpan(t *testing.T) {
	routes := support.A2ARoutes(t)
	for _, span := range []string{"1111111111111111", "2222222222222222", "3333333333333333", "4444444444444444"} {
		t.Run(span, func(t *testing.T) {
			t.Parallel()
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-aaaaaaaaaaaaaaaa-01"}, false)
			f.DecodeData([]byte(fmt.Sprintf(`{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-%s-01"}}}}`, span)), true)
			select {
			case status := <-cb.Result:
				if status != 0 {
					t.Fatalf("status %d", status)
				}
			case <-time.After(time.Second):
				t.Fatal("no decision")
			}
			if request := <-client.Requests; request.SpanID != span {
				t.Fatalf("another call's reference: %s", request.SpanID)
			}
		})
	}
}

func TestMCPObservePayloadReferenceAndNoHeaderGeneration(t *testing.T) {
	for _, transport := range []string{"", "00-0123456789abcdef0123456789abcdef-2222222222222222-01"} {
		routes := support.RouteConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
		cb := support.Callbacks{Result: make(chan int, 1)}
		f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 65536}, cb)
		h := support.Headers{":path": "/v1/chat"}
		if transport != "" {
			h["traceparent"] = transport
		}
		f.DecodeHeaders(h, false)
		f.DecodeData([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"synthetic","_meta":{"traceparent":"00-00111111111111111111111111111111-00123456789abcde-03"}}}`), true)
		select {
		case status := <-cb.Result:
			if status != 0 {
				t.Fatalf("status %d", status)
			}
		case <-time.After(time.Second):
			t.Fatal("no decision")
		}
		request := <-client.Requests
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
		routes := support.RouteConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
		cb := support.Callbacks{Result: make(chan int, 1)}
		saved := &support.Store{}
		f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: saved, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
		f.DecodeHeaders(support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
		f.DecodeData([]byte(body), true)
		if <-cb.Result != 403 || len(client.Requests) != 0 {
			t.Fatalf("invalid MCP context admitted: %s", body)
		}
		f.OnDestroy()
		if len(saved.Records) != 1 || saved.Records[0].TraceID != "0123456789abcdef0123456789abcdef" || saved.Records[0].SpanID != "2222222222222222" {
			t.Fatal("rejection lost diagnostic HTTP reference")
		}
	}
}

func TestMCPControlUsesOnlyExistingHeaderWithoutMetadata(t *testing.T) {
	for _, body := range []string{"", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`} {
		routes := support.RouteConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
		cb := support.Callbacks{Result: make(chan int, 1)}
		f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 65536}, cb)
		f.DecodeHeaders(support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
		f.DecodeData([]byte(body), true)
		if <-cb.Result != 0 {
			t.Fatal("control with valid existing header rejected")
		}
		request := <-client.Requests
		if request.SpanID != "2222222222222222" {
			t.Fatal("control header not selected")
		}
		f.OnDestroy()
	}
}

func TestExternalJSONRPCPollingDoesNotAuthorizeAgain(t *testing.T) {
	for _, method := range []string{"GetTask", "SendMessage"} {
		t.Run(method, func(t *testing.T) {
			routes := support.RouteConfig()
			routes.Routes[0].ActivityProfile = "external"
			routes.Routes[0].JSONRPCMethods = []string{"SendMessage"}
			if err := routes.Validate(); err != nil {
				t.Fatal(err)
			}
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 200}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(support.Headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
			status := f.DecodeData([]byte(`{"jsonrpc":"2.0","method":"`+method+`","params":{}}`), true)
			if method == "GetTask" {
				if status != envoy.Continue || len(client.Requests) != 0 {
					t.Fatal("polling was mediated")
				}
				return
			}
			if status != envoy.Running {
				t.Fatal("work bypassed mediation")
			}
			select {
			case <-cb.Result:
			case <-time.After(time.Second):
				t.Fatal("missing decision")
			}
			request := <-client.Requests
			if request.SpanID != "2222222222222222" {
				t.Fatal("external activity was replaced")
			}
		})
	}
}

func TestLLMRouteUsesHTTPTraceparentWithoutRewriting(t *testing.T) {
	client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.LLMRoutes(), Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 65536}, cb)
	defer f.OnDestroy()
	h := support.Headers{":path": "/llm/moderator/v1/chat/completions", "traceparent": support.SDKParent, "content-type": "application/json"}
	f.DecodeHeaders(h, false)
	f.DecodeData([]byte(support.LLMChatBody), true)
	if status := <-cb.Result; status != 0 {
		t.Fatalf("status %d", status)
	}
	if r := <-client.Requests; r.TraceID != support.SDKTrace || r.SpanID != support.SDKSpan {
		t.Fatalf("wrong reference: %+v", r)
	}
	if h["traceparent"] != support.SDKParent {
		t.Fatal("HTTP carrier rewritten")
	}
}

func TestLLMRouteRequiresHTTPActivityContext(t *testing.T) {
	spec := func(mode string) string {
		return `mediation: {outbound: {routes: [{path: /llm/v1/chat/completions, mas_id: mas, source_agent_id: source, destination_agent_id: llm, protocol: llm, item_kind: tool_call, operating_model: hosted, upstream_cluster: upstream, allow_insecure_local: true` + mode + `}]}}`
	}
	// a2a_observe and mcp_observe are already rejected by their own protocol checks.
	_, err := envoy.ReadRouteTable(support.WriteSidecarSpec(t, spec("")), "outbound")
	if err == nil || !strings.Contains(err.Error(), "llm routes require activity_context http") {
		t.Fatalf("llm route accepted or rejected for another reason: %v", err)
	}
	if _, err := envoy.ReadRouteTable(support.WriteSidecarSpec(t, spec(", activity_context: http")), "outbound"); err != nil {
		t.Fatal(err)
	}
}

func TestLLMRouteWithoutTraceparentIsRejected(t *testing.T) {
	for name, tp := range map[string]string{"missing": "", "invalid": "not-a-traceparent"} {
		t.Run(name, func(t *testing.T) {
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: support.LLMRoutes(), Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			h := support.Headers{":path": "/llm/moderator/v1/chat/completions"}
			if tp != "" {
				h["traceparent"] = tp
			}
			f.DecodeHeaders(h, false)
			f.DecodeData([]byte(support.LLMChatBody), true)
			if <-cb.Result != 403 || len(client.Requests) != 0 {
				t.Fatal("LLM call without a valid trace context was admitted")
			}
			if h["traceparent"] != tp {
				t.Fatal("trace context manufactured")
			}
		})
	}
}

func TestActiveSpanBridgeCorrelatesWithoutInventingCarrier(t *testing.T) {
	for _, parent := range []string{"", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-00", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", "invalid"} {
		t.Run(parent, func(t *testing.T) {
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			cfg := envoy.Config{ActiveSpanBridge: true, Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 100}
			cfg.Routes.Routes[0].ActivityContext = "http"
			f := support.NewHTTPFilter(cfg, cb)
			defer f.OnDestroy()
			h := support.Headers{":path": "/v1/chat", "x-ioc-active-trace-id": "0123456789abcdef0123456789abcdef", "x-ioc-active-span-id": "2222222222222222", "tracestate": "vendor=value"}
			if parent != "" {
				h["traceparent"] = parent
			}
			f.DecodeHeaders(h, true)
			select {
			case got := <-cb.Result:
				if h.Get("traceparent") != parent || h.Get(envoy.ActiveTraceIDHeader) != "" || h.Get(envoy.ActiveSpanIDHeader) != "" || h.Get("tracestate") != "vendor=value" {
					t.Fatalf("leaked, replaced or fabricated carrier: %v", h)
				}
				if parent == "invalid" {
					if got != 403 || len(client.Requests) != 0 {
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
			r := <-client.Requests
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
	h := support.Headers{":path": "/unmatched", "x-ioc-active-trace-id": "spoof", "x-ioc-active-span-id": "spoof"}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig()}, support.Callbacks{})
	defer f.OnDestroy()
	if f.DecodeHeaders(h, true) != envoy.Continue || h.Get("x-ioc-active-trace-id") != "" || h.Get("x-ioc-active-span-id") != "" {
		t.Fatalf("internal header leaked %v", h)
	}
}

func TestActiveSpanBridgeMissingContextCannotFailOpen(t *testing.T) {
	for _, ids := range [][2]string{{"", ""}, {"00000000000000000000000000000000", "2222222222222222"}, {"0123456789abcdef0123456789abcdef", "spoof"}} {
		client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
		cb := support.Callbacks{Result: make(chan int, 1)}
		f := support.NewHTTPFilter(envoy.Config{ActiveSpanBridge: true, Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: mediation.FailOpen}}, cb)
		h := support.Headers{":path": "/v1/chat", envoy.ActiveTraceIDHeader: ids[0], envoy.ActiveSpanIDHeader: ids[1]}
		f.DecodeHeaders(h, true)
		if got := <-cb.Result; got != 403 || len(client.Requests) != 0 || h.Get("traceparent") != "" {
			t.Fatalf("missing bridge bypassed or invented context: %d %v", got, h)
		}
		f.OnDestroy()
	}
}

func TestUnconfiguredBridgeHeadersCannotSupplyHTTPActivity(t *testing.T) {
	client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
	cb := support.Callbacks{Result: make(chan int, 1)}
	routes := support.RouteConfig()
	routes.Routes[0].ActivityContext = "http"
	f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}}}, cb)
	defer f.OnDestroy()
	h := support.Headers{":path": "/v1/chat", envoy.ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", envoy.ActiveSpanIDHeader: "2222222222222222"}
	f.DecodeHeaders(h, true)
	if got := <-cb.Result; got != 403 || len(client.Requests) != 0 || h.Get(envoy.ActiveTraceIDHeader) != "" || h.Get(envoy.ActiveSpanIDHeader) != "" {
		t.Fatalf("spoofed bridge trusted or leaked: %d %v", got, h)
	}
}

func TestActiveSpanBridgeDoesNotRepairEmptyOrDuplicateOriginalCarrier(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
		cb := support.Callbacks{Result: make(chan int, 1)}
		routes := support.RouteConfig()
		routes.Routes[0].ActivityContext = "http"
		f := support.NewHTTPFilter(envoy.Config{ActiveSpanBridge: true, Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}}}, cb)
		h := support.Headers{":path": "/v1/chat", "traceparent": "", envoy.ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", envoy.ActiveSpanIDHeader: "2222222222222222"}
		var request envoy.HeaderMap = h
		if duplicate {
			h["traceparent"] = "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01"
			request = support.DuplicateTraceHeaders{Headers: h}
		}
		f.DecodeHeaders(request, true)
		if got := <-cb.Result; got != 403 || len(client.Requests) != 0 {
			t.Fatalf("invalid original replaced by active context: %d", got)
		}
		f.OnDestroy()
	}
}

func TestObserveModesNeverGenerateMissingHTTPContext(t *testing.T) {
	for _, mode := range []string{"a2a_observe", "mcp_observe", "http"} {
		routes := support.RouteConfig()
		routes.Routes[0].ActivityContext = mode
		if mode == "a2a_observe" {
			routes = support.A2ARoutes(t)
		}
		if mode == "mcp_observe" {
			routes.Routes[0].Protocol = "mcp"
		}
		client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
		cb := support.Callbacks{Result: make(chan int, 1)}
		f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
		h := support.Headers{":path": "/v1/chat"}
		f.DecodeHeaders(h, true)
		if <-cb.Result != 403 || len(client.Requests) != 0 || h["traceparent"] != "" {
			t.Fatalf("mode %s manufactured context or admitted missing reference", mode)
		}
		f.OnDestroy()
	}
}

func TestObserveCorrelationReachesCFAsRegisteredExtra(t *testing.T) {
	observe := `{"traceparent":"` + support.SDKParent + `","fork_id":"fork-1","event.id":"` + support.SDKEventID + `"}`
	for name, tc := range map[string]struct {
		route func() envoy.RouteTable
		body  string
		want  map[string]string
	}{
		"a2a": {support.A2ARoutesWithSource, `{"message":{"messageId":"m1","metadata":{"observe":` + observe + `}}}`, map[string]string{cf.KeyObserveMessageID: "m1", cf.KeyObserveForkID: "fork-1", cf.KeyObserveEventID: support.SDKEventID}},
		"mcp": {support.MCPRoutes, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"_meta":{"traceparent":"` + support.SDKParent + `","event.id":"` + support.SDKEventID + `"}}}`, map[string]string{cf.KeyObserveMessageID: "4", cf.KeyObserveEventID: support.SDKEventID}},
	} {
		t.Run(name, func(t *testing.T) {
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: tc.route(), Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 65536}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
			f.DecodeData([]byte(tc.body), true)
			if status := <-cb.Result; status != 0 {
				t.Fatalf("status %d", status)
			}
			r := <-client.Requests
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
