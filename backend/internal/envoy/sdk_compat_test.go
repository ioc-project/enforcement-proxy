package envoy

import (
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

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
	f := NewHTTPFilter(Config{Routes: llmRoutes(), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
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
			f := NewHTTPFilter(Config{Routes: llmRoutes(), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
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
		"tools/call numeric id": {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add","arguments":{"a":1},"_meta":` + meta + `}}`, observeActivity{sdkTrace, sdkSpan, "1", "fork-1", "sess", "", ""}},
		"tools/list string id":  {`{"jsonrpc":"2.0","id":"req-1","method":"tools/list","params":{"_meta":` + meta + `}}`, observeActivity{sdkTrace, sdkSpan, "req-1", "fork-1", "sess", "", ""}},
		"unsampled flags":       {`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add","_meta":{"traceparent":"00-` + sdkTrace + `-` + sdkSpan + `-00"}}}`, observeActivity{sdkTrace, sdkSpan, "2", "", "", "", ""}},
		"notification no id":    {`{"jsonrpc":"2.0","method":"notifications/initialized","params":{"_meta":{"traceparent":"` + sdkParent + `"}}}`, observeActivity{sdkTrace, sdkSpan, "", "", "", "", ""}},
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
	if err != nil || got != (observeActivity{sdkTrace, sdkSpan, "9", "", "", "", ""}) {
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
	observe := `{"traceparent":"` + sdkParent + `","fork_id":"fork-1","event.id":"` + sdkEventID + `","precall.event.id":"` + sdkPreCallEventID + `"}`
	for name, tc := range map[string]struct {
		route func() RouteTable
		body  string
		want  map[string]string
	}{
		"a2a": {a2aContextRoutes2, `{"message":{"messageId":"m1","metadata":{"observe":` + observe + `}}}`, map[string]string{cf.KeyObserveMessageID: "m1", cf.KeyObserveForkID: "fork-1", cf.KeyObserveEventID: sdkEventID, cf.KeyObservePreCallEventID: sdkPreCallEventID}},
		"mcp": {mcpRoutes, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `","event.id":"` + sdkEventID + `","precall.event.id":"` + sdkPreCallEventID + `"}}}`, map[string]string{cf.KeyObserveMessageID: "4", cf.KeyObserveEventID: sdkEventID, cf.KeyObservePreCallEventID: sdkPreCallEventID}},
	} {
		t.Run(name, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := NewHTTPFilter(Config{Routes: tc.route(), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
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

const sdkPreCallEventID = "0b9bb33df3a4c1e7d6f2985b4e0a7c3d1f8e2b6a95c4d7e0f3a1b8c6d2e9f457"

func TestPreCallEventIDIsOptionalValidatedAndReachesCF(t *testing.T) {
	a2a := func(observe string) []byte {
		return []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `"` + observe + `}}}}`)
	}
	mcp := func(meta string) []byte {
		return []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `"` + meta + `}}}`)
	}
	// Both IDs travel together and stay distinct: event.id names the message.sent event, precall.event.id the
	// pre-call event that holds the input.
	got, err := a2aActivity(a2a(`,"event.id":"`+sdkEventID+`","precall.event.id":"`+sdkPreCallEventID+`"`), false)
	if err != nil || got.EventID != sdkEventID || got.PreCallEventID != sdkPreCallEventID ||
		got.extra()[cf.KeyObserveEventID] != sdkEventID || got.extra()[cf.KeyObservePreCallEventID] != sdkPreCallEventID {
		t.Fatalf("a2a pre-call event: %+v %v", got, err)
	}
	got, err = mcpActivity(mcp(`,"event.id":"`+sdkEventID+`","precall.event.id":"`+sdkPreCallEventID+`"`), false, "", "")
	if err != nil || got.EventID != sdkEventID || got.PreCallEventID != sdkPreCallEventID ||
		got.extra()[cf.KeyObserveEventID] != sdkEventID || got.extra()[cf.KeyObservePreCallEventID] != sdkPreCallEventID {
		t.Fatalf("mcp pre-call event: %+v %v", got, err)
	}
	// The new key alone does not need event.id, and the SDK that predates it sends only event.id.
	got, err = a2aActivity(a2a(`,"precall.event.id":"`+sdkPreCallEventID+`"`), false)
	if _, present := got.extra()[cf.KeyObserveEventID]; err != nil || present || got.extra()[cf.KeyObservePreCallEventID] != sdkPreCallEventID {
		t.Fatalf("a2a pre-call only: %+v %v", got, err)
	}
	got, err = mcpActivity(mcp(`,"event.id":"`+sdkEventID+`"`), false, "", "")
	if _, present := got.extra()[cf.KeyObservePreCallEventID]; err != nil || present || got.extra()[cf.KeyObserveEventID] != sdkEventID {
		t.Fatalf("mcp event only: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{"a2a absent": a2a(""), "a2a null": a2a(`,"precall.event.id":null`), "a2a empty": a2a(`,"precall.event.id":""`)} {
		got, err := a2aActivity(b, false)
		if _, present := got.extra()[cf.KeyObservePreCallEventID]; err != nil || got.PreCallEventID != "" || present {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	for name, b := range map[string][]byte{"mcp absent": mcp(""), "mcp null": mcp(`,"precall.event.id":null`)} {
		got, err := mcpActivity(b, false, "", "")
		if _, present := got.extra()[cf.KeyObservePreCallEventID]; err != nil || got.PreCallEventID != "" || present {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	for name, b := range map[string][]byte{
		"a2a non-string": a2a(`,"precall.event.id":7`),
		"a2a control":    a2a(`,"precall.event.id":"a\nb"`),
		"a2a oversized":  a2a(`,"precall.event.id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`),
	} {
		if _, err := a2aActivity(b, false); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	for name, b := range map[string][]byte{"mcp non-string": mcp(`,"precall.event.id":{}`), "mcp oversized": mcp(`,"precall.event.id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`)} {
		if _, err := mcpActivity(b, false, "", ""); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	// Two carriers must agree on the pre-call event as well.
	both := []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `","precall.event.id":"a"}}},"params":{"message":{"messageId":"m1"},"metadata":{"observe":{"traceparent":"` + sdkParent + `","precall.event.id":"b"}}}}`)
	if _, err := a2aActivity(both, false); err == nil {
		t.Fatal("conflicting pre-call events accepted")
	}
}
