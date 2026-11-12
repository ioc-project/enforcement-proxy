// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activitycontext_test

import (
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/activitycontext"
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

const sdkEventID = "9fa4c012f9366f27bd0d69bb362fd0e540f789c395bf12cba33549e707a0e3fe"

func TestA2AObserveSampledRandomFlag(t *testing.T) {
	_, err := activitycontext.A2A([]byte(`{"message":{"metadata":{"observe":{"traceparent":"00-68b4514f3f3d21f5ea3615099374b0e5-e8175960cbbe4aa5-03"}}}}`), false)
	if err != nil {
		t.Fatal(err)
	}
}

func TestA2AObservePathIsCaseSensitive(t *testing.T) {
	_, err := activitycontext.A2A([]byte(`{"Message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`), false)
	if err == nil {
		t.Fatal("non-A2A field shape accepted")
	}
}

func TestA2AReferenceAcceptsSDKPayloads(t *testing.T) {
	observe := `{"traceparent":"` + sdkParent + `","baggage":"execution.` + sdkParent + `=sess","session_id":"sess","last_agent_span_id":"1","last_agent_trace_id":"2","last_agent_name":"planner","agent_sequence":2,"fork_id":"fork-1"}`
	for name, body := range map[string]string{
		"rest SendMessageRequest (message.metadata)":     `{"message":{"messageId":"m1","role":"ROLE_USER","parts":[{"text":"hi"}],"metadata":{"observe":` + observe + `}}}`,
		"legacy JSON-RPC message/send (params.metadata)": `{"jsonrpc":"2.0","id":"1","method":"message/send","params":{"message":{"messageId":"m1","role":"user","parts":[{"kind":"text","text":"hi"}]},"metadata":{"observe":` + observe + `}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := activitycontext.A2A([]byte(body), false)
			if err != nil {
				t.Fatal(err)
			}
			want := activitycontext.Activity{TraceID: sdkTrace, SpanID: sdkSpan, MessageID: "m1", ForkID: "fork-1", SessionID: "sess"}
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
	got, err := activitycontext.A2A(body("", ""), false)
	if err != nil || got.MessageID != "" || got.ForkID != "" || got.Extra() != nil {
		t.Fatalf("absent IDs: %+v %v", got, err)
	}
	got, err = activitycontext.A2A(body(`"messageId":"",`, `,"fork_id":null`), false)
	if err != nil || got.MessageID != "" || got.ForkID != "" {
		t.Fatalf("empty/null IDs: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{
		"non-string message id": body(`"messageId":7,`, ""),
		"control in message id": body(`"messageId":"a\nb",`, ""),
		"oversized fork id":     body("", `,"fork_id":"`+strings.Repeat("x", cf.MaxCorrelationIDLen+1)+`"`),
		"non-string fork id":    body("", `,"fork_id":{}`),
	} {
		if _, err := activitycontext.A2A(b, false); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestA2AActivityAcceptsUnsampledContext(t *testing.T) {
	got, err := activitycontext.A2A([]byte(`{"message":{"metadata":{"observe":{"traceparent":"00-`+sdkTrace+`-`+sdkSpan+`-00"}}}}`), false)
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
	if _, err := activitycontext.A2A(body(sdkParent, other), false); err == nil {
		t.Fatal("conflicting carriers accepted")
	}
	if got, err := activitycontext.A2A(body(sdkParent, sdkParent), false); err != nil || got.SpanID != sdkSpan {
		t.Fatalf("identical carriers rejected: %v", err)
	}
	if _, err := activitycontext.A2A(body(sdkParent, "bad"), false); err == nil {
		t.Fatal("invalid second carrier ignored")
	}
}

func TestMCPReferenceAcceptsSDKPayloads(t *testing.T) {
	meta := `{"traceparent":"` + sdkParent + `","baggage":"k=v","session.id":"sess","source_agent":"planner","target_agent":"mcp://math-server","agent_sequence":2,"fork_id":"fork-1"}`
	for name, tc := range map[string]struct {
		body string
		want activitycontext.Activity
	}{
		"tools/call numeric id": {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add","arguments":{"a":1},"_meta":` + meta + `}}`, activitycontext.Activity{TraceID: sdkTrace, SpanID: sdkSpan, MessageID: "1", ForkID: "fork-1", SessionID: "sess", EventID: ""}},
		"tools/list string id":  {`{"jsonrpc":"2.0","id":"req-1","method":"tools/list","params":{"_meta":` + meta + `}}`, activitycontext.Activity{TraceID: sdkTrace, SpanID: sdkSpan, MessageID: "req-1", ForkID: "fork-1", SessionID: "sess", EventID: ""}},
		"unsampled flags":       {`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add","_meta":{"traceparent":"00-` + sdkTrace + `-` + sdkSpan + `-00"}}}`, activitycontext.Activity{TraceID: sdkTrace, SpanID: sdkSpan, MessageID: "2", ForkID: "", SessionID: "", EventID: ""}},
		"notification no id":    {`{"jsonrpc":"2.0","method":"notifications/initialized","params":{"_meta":{"traceparent":"` + sdkParent + `"}}}`, activitycontext.Activity{TraceID: sdkTrace, SpanID: sdkSpan, MessageID: "", ForkID: "", SessionID: "", EventID: ""}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := activitycontext.MCP([]byte(tc.body), false, "", "")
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
	got, err := activitycontext.MCP([]byte(`{"jsonrpc":"2.0","id":9,"method":"tools/list","params":{}}`), false, sdkTrace, sdkSpan)
	if err != nil || got != (activitycontext.Activity{TraceID: sdkTrace, SpanID: sdkSpan, MessageID: "9", ForkID: "", SessionID: "", EventID: ""}) {
		t.Fatalf("got %+v %v", got, err)
	}
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":{},"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":true,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `","fork_id":7}}}`,
	} {
		if _, err := activitycontext.MCP([]byte(body), false, sdkTrace, sdkSpan); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

func TestSessionIDIsOptionalValidatedAndReachesCF(t *testing.T) {
	a2a := func(observe string) []byte {
		return []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `"` + observe + `}}}}`)
	}
	mcp := func(meta string) []byte {
		return []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `"` + meta + `}}}`)
	}
	got, err := activitycontext.A2A(a2a(`,"session_id":"sess-1"`), false)
	if err != nil || got.SessionID != "sess-1" || got.Extra()[cf.KeyObserveSessionID] != "sess-1" {
		t.Fatalf("a2a session: %+v %v", got, err)
	}
	got, err = activitycontext.MCP(mcp(`,"session.id":"sess-2"`), false, "", "")
	if err != nil || got.SessionID != "sess-2" || got.Extra()[cf.KeyObserveSessionID] != "sess-2" {
		t.Fatalf("mcp session: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{"a2a absent": a2a(""), "a2a null": a2a(`,"session_id":null`), "a2a empty": a2a(`,"session_id":""`)} {
		if got, err := activitycontext.A2A(b, false); err != nil || got.SessionID != "" {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	for name, b := range map[string][]byte{
		"a2a non-string": a2a(`,"session_id":7`),
		"a2a control":    a2a(`,"session_id":"a\nb"`),
		"a2a oversized":  a2a(`,"session_id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`),
	} {
		if _, err := activitycontext.A2A(b, false); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	for name, b := range map[string][]byte{"mcp non-string": mcp(`,"session.id":{}`), "mcp oversized": mcp(`,"session.id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`)} {
		if _, err := activitycontext.MCP(b, false, "", ""); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	// Two carriers must agree on the session as well.
	both := []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `","session_id":"a"}}},"params":{"message":{"messageId":"m1"},"metadata":{"observe":{"traceparent":"` + sdkParent + `","session_id":"b"}}}}`)
	if _, err := activitycontext.A2A(both, false); err == nil {
		t.Fatal("conflicting sessions accepted")
	}
}

func TestEventIDIsOptionalValidatedAndReachesCF(t *testing.T) {
	a2a := func(observe string) []byte {
		return []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `"` + observe + `}}}}`)
	}
	mcp := func(meta string) []byte {
		return []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"traceparent":"` + sdkParent + `"` + meta + `}}}`)
	}
	got, err := activitycontext.A2A(a2a(`,"event.id":"`+sdkEventID+`"`), false)
	if err != nil || got.EventID != sdkEventID || got.Extra()[cf.KeyObserveEventID] != sdkEventID {
		t.Fatalf("a2a event: %+v %v", got, err)
	}
	got, err = activitycontext.MCP(mcp(`,"event.id":"`+sdkEventID+`"`), false, "", "")
	if err != nil || got.EventID != sdkEventID || got.Extra()[cf.KeyObserveEventID] != sdkEventID {
		t.Fatalf("mcp event: %+v %v", got, err)
	}
	for name, b := range map[string][]byte{"a2a absent": a2a(""), "a2a null": a2a(`,"event.id":null`), "a2a empty": a2a(`,"event.id":""`)} {
		got, err := activitycontext.A2A(b, false)
		if _, present := got.Extra()[cf.KeyObserveEventID]; err != nil || got.EventID != "" || present {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	for name, b := range map[string][]byte{"mcp absent": mcp(""), "mcp null": mcp(`,"event.id":null`)} {
		got, err := activitycontext.MCP(b, false, "", "")
		if _, present := got.Extra()[cf.KeyObserveEventID]; err != nil || got.EventID != "" || present {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	for name, b := range map[string][]byte{
		"a2a non-string": a2a(`,"event.id":7`),
		"a2a control":    a2a(`,"event.id":"a\nb"`),
		"a2a oversized":  a2a(`,"event.id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`),
	} {
		if _, err := activitycontext.A2A(b, false); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	for name, b := range map[string][]byte{"mcp non-string": mcp(`,"event.id":{}`), "mcp oversized": mcp(`,"event.id":"` + strings.Repeat("x", cf.MaxCorrelationIDLen+1) + `"`)} {
		if _, err := activitycontext.MCP(b, false, "", ""); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	// Two carriers must agree on the event as well.
	both := []byte(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":"` + sdkParent + `","event.id":"a"}}},"params":{"message":{"messageId":"m1"},"metadata":{"observe":{"traceparent":"` + sdkParent + `","event.id":"b"}}}}`)
	if _, err := activitycontext.A2A(both, false); err == nil {
		t.Fatal("conflicting events accepted")
	}
}
