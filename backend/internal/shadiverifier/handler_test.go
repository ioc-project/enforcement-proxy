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
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/google/uuid"
)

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
	h, err := NewHandler(testConfig(), mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024, Redactors: []*regexp.Regexp{regexp.MustCompile(`secret`)}}}, 4096, 100*time.Millisecond)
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

func TestPrecallEventReferenceIsForwardedAndValidated(t *testing.T) {
	calls := 0
	h, _ := newTestHandler(t, func(_ context.Context, r cf.Request) (req.Action, error) {
		calls++
		if r.Extra[cf.KeyObservePreCallEventID] != "native-precall-123" {
			t.Fatalf("missing pre-call reference: %+v", r.Extra)
		}
		return req.ActionAllow, nil
	})
	data, _ := json.Marshal(testRequest())
	var event map[string]any
	_ = json.Unmarshal(data, &event)
	event["precall_event_id"] = "native-precall-123"
	if w := serve(h, "/evaluate", event, "spiffe://test/sender"); w.Code != 200 || calls != 1 {
		t.Fatalf("pre-call reference rejected: %d %s calls=%d", w.Code, w.Body, calls)
	}
	for _, id := range []string{"line\nbreak", strings.Repeat("x", 257)} {
		event["precall_event_id"] = id
		if w := serve(h, "/evaluate", event, "spiffe://test/sender"); w.Code != 400 || calls != 1 {
			t.Fatalf("invalid pre-call reference reached CF: %d calls=%d", w.Code, calls)
		}
	}
}
