// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadiverifier

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/google/uuid"
)

type testActiveGate struct{}

func (testActiveGate) Check() error { return nil }
func (testActiveGate) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "test-epoch", Generation: "test-generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, nil
}

type cfFunc func(context.Context, cf.Request) (req.Action, error)

func (f cfFunc) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }
func (cfFunc) Close() error                                                         { return nil }

type records struct {
	sync.Mutex
	values []req.Record
}

func (s *records) Create(_ context.Context, r req.Record) error {
	s.Lock()
	defer s.Unlock()
	s.values = append(s.values, r)
	return nil
}

func testConfig() Config {
	return Config{Hosts: []Host{
		{CertificateURI: "spiffe://test/sender", MASID: "mas", AgentID: "agent-a", LocalAgent: "sender", DID: "did:key:sender", SLIMName: "test/mas/sender"},
		{CertificateURI: "spiffe://test/receiver", MASID: "mas", AgentID: "agent-b", LocalAgent: "receiver", DID: "did:key:receiver", SLIMName: "test/mas/receiver"},
	}, Routes: []Route{{Source: "sender", Destination: "receiver"}}}
}
func testRequest() Request {
	return Request{EvaluationID: uuid.NewString(), MessageID: "reusable-message-id", LocalAgent: "sender", DestinationDID: "did:key:receiver", Point: "sender", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", SendTraceID: "0123456789abcdef0123456789abcdef", SendSpanID: "fedcba9876543210"}
}
func newTestHandler(t *testing.T, client cfFunc) (*Handler, *records) {
	t.Helper()
	store := new(records)
	h, err := newHandler(testConfig(), mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024, Redactors: []*regexp.Regexp{regexp.MustCompile(`secret`)}}}, 4096, 100*time.Millisecond, testActiveGate{})
	if err != nil {
		t.Fatal(err)
	}
	return h, store
}
func serve(h *Handler, path string, body any, identity string) *httptest.ResponseRecorder {
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
	if identity != "" {
		uri, _ := url.Parse(identity)
		cert := &x509.Certificate{URIs: []*url.URL{uri}}
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestEvaluationUsesBoundIdentityAndActivity(t *testing.T) {
	event := testRequest()
	calls := 0
	h, store := newTestHandler(t, func(_ context.Context, r cf.Request) (req.Action, error) {
		calls++
		if r.MASID != "mas" || r.SourceAgentID != "agent-a" || r.DestinationAgentID != "agent-b" || r.TraceID != event.TraceID || r.SpanID != event.SpanID {
			t.Fatalf("incorrect protected activity: %+v", r)
		}
		if r.Extra[cf.KeyAdapter] != cf.AdapterSHADIVerifier || r.Extra[cf.KeySLIMSessionID] != "" {
			t.Fatalf("incorrect metadata: %+v", r.Extra)
		}
		return req.ActionAllow, nil
	})
	w := serve(h, "/evaluate", event, "spiffe://test/sender")
	var response Response
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	if w.Code != 200 || response.Decision != "allow" || response.EvaluationID != event.EvaluationID || calls != 1 || len(store.values) != 1 {
		t.Fatalf("response %d %s calls=%d", w.Code, w.Body, calls)
	}
	r := store.values[0]
	if r.ID != response.AuthorizationRecordID || r.Authorization.MessageID != event.MessageID || r.Authorization.SendSpanID != event.SendSpanID || r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified {
		t.Fatalf("dishonest authorization: %+v", r)
	}
	if _, err := auditcodec.FromProto(auditcodec.ToProto(r)); err != nil {
		t.Fatal(err)
	}
}

func TestActivityDecisionDeadlineRejectsExpiredBeforeCFAndClampsFuture(t *testing.T) {
	for _, offset := range []time.Duration{-time.Second, 30 * time.Millisecond, time.Hour} {
		calls := 0
		h, _ := newTestHandler(t, func(ctx context.Context, _ cf.Request) (req.Action, error) {
			calls++
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 100*time.Millisecond {
				t.Error("missing bounded deadline")
			}
			if offset == 30*time.Millisecond && time.Until(deadline) > 30*time.Millisecond {
				t.Error("publication budget reset")
			}
			return req.ActionAllow, nil
		})
		event := testRequest()
		data, _ := json.Marshal(event)
		var payload map[string]any
		_ = json.Unmarshal(data, &payload)
		payload["decision_deadline_ms"] = time.Now().Add(offset).UnixMilli()
		w := serve(h, "/evaluate", payload, "spiffe://test/sender")
		if offset < 0 {
			if calls != 0 || w.Code < 400 {
				t.Fatalf("expired decision called CF: %d %d", calls, w.Code)
			}
		} else if calls != 1 || w.Code != 200 {
			t.Fatalf("valid deadline rejected: %d %d %s", calls, w.Code, w.Body)
		}
	}
}

// The original deadline includes delivery of a classified timeout receipt.
func TestActivityDeadlineLeavesTimeForTimeoutReceipt(t *testing.T) {
	carrier := time.Now().Add(500 * time.Millisecond)
	h, store := newTestHandler(t, func(ctx context.Context, _ cf.Request) (req.Action, error) {
		deadline, _ := ctx.Deadline()
		if carrier.Sub(deadline) < 40*time.Millisecond {
			t.Fatal("CF consumed the response budget")
		}
		<-ctx.Done()
		return req.ActionUnspecified, ctx.Err()
	})
	h.timeout = time.Second
	event := testRequest()
	event.ApplicationEvidence = true
	event.DecisionDeadlineMS = json.RawMessage([]byte(fmt.Sprint(carrier.UnixMilli())))
	response := serve(h, "/evaluate", event, "spiffe://test/sender")
	var verdict Response
	if err := json.Unmarshal(response.Body.Bytes(), &verdict); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusServiceUnavailable || verdict.Decision != "deny" || verdict.AuthorizationRecordID == "" || verdict.DegradationReason == "" {
		t.Fatalf("missing timeout receipt: %d %s", response.Code, response.Body)
	}
	if !time.Now().Before(carrier) {
		t.Fatal("receipt arrived after host deadline")
	}
	if len(store.values) != 1 || store.values[0].ID != verdict.AuthorizationRecordID {
		t.Fatal("missing authorization")
	}
}

func TestActivityDecisionDeadlineMalformedCannotReachCF(t *testing.T) {
	h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called")
		return req.ActionAllow, nil
	})
	for _, deadline := range []any{0, -1, "123", 1.5, nil} {
		data, _ := json.Marshal(testRequest())
		var payload map[string]any
		_ = json.Unmarshal(data, &payload)
		payload["decision_deadline_ms"] = deadline
		if w := serve(h, "/evaluate", payload, "spiffe://test/sender"); w.Code < 400 {
			t.Fatalf("accepted deadline=%v", deadline)
		}
	}
}

func TestNoExplicitAllowNeverPermitsSend(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action req.Action
		err    error
		delay  time.Duration
		status int
	}{
		{"block", req.ActionBlock, nil, 0, 200}, {"modify", req.ActionModify, nil, 0, 503}, {"unknown", req.ActionUnspecified, nil, 0, 503}, {"outage", req.ActionUnspecified, errors.New("unavailable"), 0, 503}, {"late approval", req.ActionAllow, nil, 120 * time.Millisecond, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, store := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) { time.Sleep(tc.delay); return tc.action, tc.err })
			w := serve(h, "/evaluate", testRequest(), "spiffe://test/sender")
			var response Response
			_ = json.Unmarshal(w.Body.Bytes(), &response)
			if w.Code != tc.status || response.Decision != "deny" || len(store.values) != 1 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if _, err := auditcodec.FromProto(auditcodec.ToProto(store.values[0])); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInvalidRequestsCannotReachCF(t *testing.T) {
	h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called for invalid request")
		return req.ActionAllow, nil
	})
	for _, tc := range []struct {
		name, identity string
		change         func(*Request)
	}{
		{"no cert", "", func(*Request) {}}, {"unregistered cert", "spiffe://test/outsider", func(*Request) {}}, {"spoof source", "spiffe://test/sender", func(r *Request) { r.LocalAgent = "receiver" }}, {"spoof destination", "spiffe://test/sender", func(r *Request) { r.DestinationDID = "did:key:other" }}, {"receiver gate", "spiffe://test/sender", func(r *Request) { r.Point = "receiver" }}, {"bad activity", "spiffe://test/sender", func(r *Request) { r.SpanID = "bad" }}, {"send is activity", "spiffe://test/sender", func(r *Request) { r.SpanID = r.SendSpanID }}, {"mixed trace", "spiffe://test/sender", func(r *Request) { r.SendTraceID = strings.Repeat("a", 32) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := testRequest()
			tc.change(&event)
			w := serve(h, "/evaluate", event, tc.identity)
			if w.Code < 400 {
				t.Fatalf("accepted: %s", w.Body)
			}
		})
	}
	if w := serve(h, "/evaluate", map[string]any{"prompt": "secret"}, "spiffe://test/sender"); w.Code != 400 {
		t.Fatalf("unknown field: %d", w.Code)
	}
	if w := serve(h, "/evaluate", strings.Repeat("x", 5000), "spiffe://test/sender"); w.Code != 413 {
		t.Fatalf("body limit: %d", w.Code)
	}
	h.slots = make(chan struct{})
	if w := serve(h, "/evaluate", testRequest(), "spiffe://test/sender"); w.Code != 503 {
		t.Fatalf("saturation: %d", w.Code)
	}
}

func TestUnregisteredRouteIsAuditedWithoutCF(t *testing.T) {
	h, store := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called")
		return req.ActionAllow, nil
	})
	r := testRequest()
	r.LocalAgent = "receiver"
	r.DestinationDID = "did:key:sender"
	w := serve(h, "/evaluate", r, "spiffe://test/receiver")
	if w.Code != 503 || len(store.values) != 1 || store.values[0].DegradationReason != "local_validation" {
		t.Fatalf("%d %s %+v", w.Code, w.Body, store.values)
	}
}

func TestResponseCaptureIsLinkedRedactedAndSeparate(t *testing.T) {
	h, store := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("response called CF")
		return req.ActionAllow, nil
	})
	text := "secret response"
	now := time.Now().UTC()
	event := ObservationRequest{Request: testRequest(), RecordID: uuid.NewString(), AuthorizationRecordID: uuid.NewString(), StartedAt: now, CompletedAt: now.Add(time.Second), LatencyMs: 1000, Response: &text, OriginalResponseBytes: int64(len(text))}
	w := serve(h, "/observations", event, "spiffe://test/sender")
	if w.Code != 202 || len(store.values) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := store.values[0]
	if r.Authorization != nil || r.ReturnedDisposition != req.ActionUnspecified || r.ResponseObservation.AuthorizationRecordID != event.AuthorizationRecordID || strings.Contains(string(r.ResponseObservation.ResponseForm.Body), "secret") {
		t.Fatalf("invalid reply record: %+v", r)
	}
	event.ErrorCode = "unbounded arbitrary error"
	if w = serve(h, "/observations", event, "spiffe://test/sender"); w.Code != 400 {
		t.Fatalf("invalid error: %d", w.Code)
	}
}

func TestConcurrentEvaluationsNeverExchangeIDs(t *testing.T) {
	h, store := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := testRequest()
			w := serve(h, "/evaluate", r, "spiffe://test/sender")
			var response Response
			_ = json.Unmarshal(w.Body.Bytes(), &response)
			if w.Code != 200 || response.EvaluationID != r.EvaluationID {
				t.Errorf("mixed evaluation: %d %s", w.Code, w.Body)
			}
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, r := range store.values {
		if seen[r.Authorization.EvaluationID] {
			t.Fatal("repeated evaluation identity")
		}
		seen[r.Authorization.EvaluationID] = true
	}
	if len(seen) != 20 {
		t.Fatalf("records=%d", len(seen))
	}
}

func TestSessionIDReachesCFAsRegisteredExtraWhenTheSenderProvidesIt(t *testing.T) {
	for _, tc := range []struct{ name, session string }{{"present", "noa-trip-planner-mas_1234"}, {"absent", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			event := testRequest()
			event.SessionID = tc.session
			h, _ := newTestHandler(t, func(_ context.Context, r cf.Request) (req.Action, error) {
				got, present := r.Extra[cf.KeyObserveSessionID]
				if got != tc.session || present != (tc.session != "") {
					t.Fatalf("extra %v, want session %q", r.Extra, tc.session)
				}
				return req.ActionAllow, nil
			})
			if w := serve(h, "/evaluate", event, "spiffe://test/sender"); w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
}

func TestMalformedSessionIDCannotReachCF(t *testing.T) {
	h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called for a malformed session ID")
		return req.ActionAllow, nil
	})
	for name, session := range map[string]string{"control": "a\nb", "oversized": strings.Repeat("x", cf.MaxCorrelationIDLen+1)} {
		t.Run(name, func(t *testing.T) {
			event := testRequest()
			event.SessionID = session
			if w := serve(h, "/evaluate", event, "spiffe://test/sender"); w.Code < 400 {
				t.Fatalf("accepted: %s", w.Body)
			}
		})
	}
}

func TestHostReportsAppliedResultWithoutCallingCF(t *testing.T) {
	h, store := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Fatal("application report called CF")
		return req.ActionAllow, nil
	})
	now := time.Now().UTC()
	text := "reply"
	event := map[string]any{}
	raw, _ := json.Marshal(ObservationRequest{Request: testRequest(), RecordID: uuid.NewString(), AuthorizationRecordID: uuid.NewString(), StartedAt: now, CompletedAt: now, Response: &text, OriginalResponseBytes: int64(len(text))})
	_ = json.Unmarshal(raw, &event)
	event["returned_disposition"] = "allow"
	event["applied_outcome"] = "allowed"
	event["upstream_invocation"] = "completed"
	w := serve(h, "/observations", event, "spiffe://test/sender")
	if w.Code != 202 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	if len(store.values) != 1 || store.values[0].AppliedOutcome != req.OutcomeAllowed || store.values[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%+v", store.values)
	}
}

func TestApplicationReceiptFieldsAreOptInForOlderHosts(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionBlock, nil })
		event := testRequest()
		event.ApplicationEvidence = enabled
		w := serve(h, "/evaluate", event, "spiffe://test/sender")
		var result map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &result)
		_, present := result["returned_disposition"]
		if w.Code != 200 || present != enabled {
			t.Fatalf("opt-in=%v status=%d body=%s", enabled, w.Code, w.Body)
		}
		if enabled && result["returned_disposition"] != "block" {
			t.Fatalf("wrong receipt: %s", w.Body)
		}
	}
}

func TestBlockAtAuthorizationDeadlineRetainsDegradedReceipt(t *testing.T) {
	h, _ := newTestHandler(t, func(ctx context.Context, _ cf.Request) (req.Action, error) { <-ctx.Done(); return req.ActionBlock, nil })
	event := testRequest()
	event.ApplicationEvidence = true
	w := serve(h, "/evaluate", event, "spiffe://test/sender")
	var receipt Response
	_ = json.Unmarshal(w.Body.Bytes(), &receipt)
	if w.Code != 503 || receipt.Decision != "deny" || receipt.ReturnedDisposition != req.ActionBlock || receipt.DegradationReason != "posture=fail_closed trigger=authorization_deadline" || receipt.AuthorizationRecordID == "" {
		t.Fatalf("invalid deadline receipt: %d %s", w.Code, w.Body)
	}
}

func mcpRequest() Request {
	r := testRequest()
	r.Protocol, r.DestinationDID, r.Destination, r.ToolName = "mcp", "", "test/mas/receiver", "calculate"
	return r
}

func mcpHandler(t *testing.T, client cfFunc) (*Handler, *records) {
	t.Helper()
	c := testConfig()
	c.Routes = append(c.Routes, Route{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"calculate"}})
	store := new(records)
	h, err := newHandler(c, mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 16}}, 4096, 100*time.Millisecond, testActiveGate{})
	if err != nil {
		t.Fatal(err)
	}
	return h, store
}

func TestMCPAuthorizationUsesBoundSourceLogicalTargetAndToolKind(t *testing.T) {
	calls := 0
	event := mcpRequest()
	event.SessionID, event.EventID = "sdk-session", "sdk-event"
	h, store := mcpHandler(t, func(_ context.Context, r cf.Request) (req.Action, error) {
		calls++
		if r.Extra[cf.KeyObserveSessionID] != event.SessionID || r.Extra[cf.KeyObserveEventID] != event.EventID {
			t.Fatalf("lost SDK references: %+v", r.Extra)
		}
		if r.SourceAgentID != "agent-a" || r.DestinationAgentID != "agent-b" || r.Extra[cf.KeyItemKind] != cf.ItemKindToolCall || r.Extra[cf.KeySLIMDestination] != "test/mas/receiver" || r.Extra[cf.KeySLIMSessionID] != "" {
			t.Fatalf("wrong MCP reference: %+v", r)
		}
		return req.ActionAllow, nil
	})
	w := serve(h, "/evaluate", event, "spiffe://test/sender")
	var response Response
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	if w.Code != 200 || response.Decision != "allow" || calls != 1 || len(store.values) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := store.values[0]
	if r.Protocol != "mcp" || r.ItemKind != "mcp.tool_call" || !strings.HasSuffix(r.Route, "/tools/call/calculate") || r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified {
		t.Fatalf("dishonest MCP auth: %+v", r)
	}
}

func TestMCPInvalidOrUnregisteredToolNeverCallsCF(t *testing.T) {
	for _, change := range []func(*Request){
		func(r *Request) { r.ToolName = "other" }, func(r *Request) { r.ToolName = "*" },
		func(r *Request) { r.Destination = "test/mas/unknown" }, func(r *Request) { r.DestinationDID = "did:key:receiver" },
		func(r *Request) { r.Protocol = "a2a" }, func(r *Request) { r.LocalAgent = "receiver" },
	} {
		h, _ := mcpHandler(t, func(context.Context, cf.Request) (req.Action, error) {
			t.Error("invalid request reached CF")
			return req.ActionAllow, nil
		})
		r := mcpRequest()
		change(&r)
		if w := serve(h, "/evaluate", r, "spiffe://test/sender"); w.Code < 400 {
			t.Fatalf("accepted %s", w.Body)
		}
	}
	h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("A2A route accepted MCP")
		return req.ActionAllow, nil
	})
	if w := serve(h, "/evaluate", mcpRequest(), "spiffe://test/sender"); w.Code < 400 {
		t.Fatal("MCP reused A2A grant")
	}
}

func TestMCPResponseUsesExistingLinkedCaptureWithoutAnotherDecision(t *testing.T) {
	h, store := mcpHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("reply called CF")
		return req.ActionAllow, nil
	})
	text := strings.Repeat("reply", 20)
	now := time.Now().UTC()
	event := ObservationRequest{Request: mcpRequest(), RecordID: uuid.NewString(), AuthorizationRecordID: uuid.NewString(), StartedAt: now, CompletedAt: now.Add(time.Second), LatencyMs: 1000, Response: &text, OriginalResponseBytes: int64(len(text))}
	if w := serve(h, "/observations", event, "spiffe://test/sender"); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := store.values[0]
	if r.Protocol != "mcp" || r.Authorization != nil || r.ResponseObservation.AuthorizationRecordID != event.AuthorizationRecordID || len(r.ResponseObservation.ResponseForm.Body) > 16 {
		t.Fatalf("invalid reply %+v", r)
	}
}

func TestMCPRouteConfigRequiresExplicitBoundedTools(t *testing.T) {
	for _, route := range []Route{
		{Source: "sender", Destination: "receiver", Protocol: "mcp"},
		{Source: "sender", Destination: "receiver", Protocol: "other", Tools: []string{"calculate"}},
		{Source: "sender", Destination: "receiver", Tools: []string{"calculate"}},
		{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"*"}},
		{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"calculate", "calculate"}},
	} {
		c := testConfig()
		c.Routes = append(c.Routes, route)
		if c.Validate() == nil {
			t.Fatalf("accepted %+v", route)
		}
	}
}

func (testActiveGate) Checkpoint() (uint64, error) { return 1, nil }
func (testActiveGate) CheckCheckpoint(token uint64) error {
	if token != 1 {
		return runtimegate.ErrInactive
	}
	return nil
}
