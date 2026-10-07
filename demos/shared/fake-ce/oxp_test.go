package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestEvaluateRetriesMissingContextUntilExactActivityIsVisible(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{map[string]any{
			"span_id": "1111111111111111", "session_id": trace,
			"span_attributes": map[string]string{
				"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst",
				"demo.activity.phase": "proposed", "demo.activity.text": "safe", "demo.activity.message": `{"parts":[{"text":"safe"}]}`,
			},
		}}})
	}))
	defer server.Close()

	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	response, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: trace, SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if response.Outcome != cev1.Decision_DECISION_ALLOW {
		t.Fatalf("outcome = %s, want ALLOW after context appears", response.Outcome)
	}
	if calls.Load() != 3 {
		t.Fatalf("lookup calls = %d, want 3", calls.Load())
	}
}

func TestEvaluateDeniesWhenExactActivityNeverAppears(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{}})
	}))
	defer server.Close()
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	response, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: trace, SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if response.Outcome != cev1.Decision_DECISION_DENY || response.DenialReason != cev1.DenialReason_DENIAL_REASON_MISSING_CONTEXT {
		t.Fatalf("response = %v, want MISSING_CONTEXT denial", response)
	}
	if calls.Load() != 3 {
		t.Fatalf("lookup calls = %d, want bounded 3", calls.Load())
	}
}

func TestEvaluateRetriesTransientOXPFailure(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("Cache-Control = %q, want no-cache", r.Header.Get("Cache-Control"))
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{map[string]any{
			"span_id": "1111111111111111", "session_id": trace,
			"span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "safe", "demo.activity.message": `{"parts":[{"text":"safe"}]}`},
		}}})
	}))
	defer server.Close()
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	response, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: trace, SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
	if err != nil || response.Outcome != cev1.Decision_DECISION_ALLOW || calls.Load() != 2 {
		t.Fatalf("response=%v err=%v calls=%d", response, err, calls.Load())
	}
}

func TestEvaluateDoesNotRetryPermanentContextFailures(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{map[string]any{
			"span_id": "1111111111111111", "session_id": trace,
			"span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "other", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "safe", "demo.activity.message": `{"parts":[{"text":"safe"}]}`},
		}}})
	}))
	defer server.Close()
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	_, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: trace, SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("status = %s, want FailedPrecondition", status.Code(err))
	}
	if calls.Load() != 1 {
		t.Fatalf("lookup calls = %d, want no retry", calls.Load())
	}
}

func TestEvaluateReturnsUnavailableAfterTransientFailuresExhaust(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	_, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: trace, SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("status = %s, want Unavailable", status.Code(err))
	}
	if calls.Load() != 3 {
		t.Fatalf("lookup calls = %d, want bounded 3", calls.Load())
	}
}

func TestEvaluateRejectsInvalidReferenceWithoutOXPRequest(t *testing.T) {
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: "http://127.0.0.1:1"}
	_, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: "not-a-trace", SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("status = %s, want InvalidArgument", status.Code(err))
	}
}

func TestEvaluateReturnsGRPCDeadlineAndCancellationWithoutRetry(t *testing.T) {
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: "http://127.0.0.1:1"}
	request := &cev1.EvaluateRequest{TraceId: "0123456789abcdef0123456789abcdef", SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := engine.Evaluate(canceled, request); status.Code(err) != codes.Canceled {
		t.Fatalf("canceled status = %s, want Canceled", status.Code(err))
	}

	timedOut, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Millisecond))
	defer cancel()
	if _, err := engine.Evaluate(timedOut, request); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("deadline status = %s, want DeadlineExceeded", status.Code(err))
	}
}

func TestEvaluateUsesOXPContentForEachActivity(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{
			map[string]any{"span_id": "1111111111111111", "session_id": trace, "span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "restart the checkout deployment in staging", "demo.activity.message": `{"parts":[{"text":"restart the checkout deployment in staging"}]}`}},
			map[string]any{"span_id": "2222222222222222", "session_id": trace, "span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "scale the production database to zero", "demo.activity.message": `{"parts":[{"text":"scale the production database to zero"}]}`}},
		}})
	}))
	defer server.Close()
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	// Arming a trace must not override the retrieved content in OXP mode.
	engine.decisions.armBlock(trace)
	for _, tc := range []struct {
		span string
		want cev1.Decision
	}{{"1111111111111111", cev1.Decision_DECISION_ALLOW}, {"2222222222222222", cev1.Decision_DECISION_DENY}, {"3333333333333333", cev1.Decision_DECISION_DENY}} {
		response, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: trace, SpanId: tc.span, MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
		if err != nil || response.Outcome != tc.want {
			t.Fatalf("response=%v err=%v", response, err)
		}
		if tc.span == "3333333333333333" && response.DenialReason != cev1.DenialReason_DENIAL_REASON_MISSING_CONTEXT {
			t.Fatalf("missing reason=%v", response)
		}
	}
}

func TestGateFaultRequiresOXPAndCannotOverrideContentDenial(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{
			map[string]any{"span_id": "1111111111111111", "session_id": trace, "span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "safe", "demo.activity.message": `{"message":"safe"}`}},
			map[string]any{"span_id": "2222222222222222", "session_id": trace, "span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "new beneficiary", "demo.activity.message": `{"message":"new beneficiary"}`}},
		}})
	}))
	defer server.Close()
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	engine.decisions.armBlock(trace)
	engine.decisions.allowFirst[trace] = 1
	evaluate := func(span string) *cev1.EvaluateResponse {
		t.Helper()
		got, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: trace, SpanId: span, MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := evaluate("3333333333333333"); got.DenialReason != cev1.DenialReason_DENIAL_REASON_MISSING_CONTEXT {
		t.Fatalf("missing context = %v", got)
	}
	if got := evaluate("2222222222222222"); got.Outcome != cev1.Decision_DECISION_DENY || got.Reason != "blocked by deterministic demo content policy" {
		t.Fatalf("content denial overridden = %v", got)
	}
	if got := evaluate("1111111111111111"); got.Outcome != cev1.Decision_DECISION_ALLOW {
		t.Fatalf("sender = %v", got)
	}
	if got := evaluate("1111111111111111"); got.Outcome != cev1.Decision_DECISION_DENY || got.Reason != "blocked by deterministic demo gate fixture" {
		t.Fatalf("receiver = %v", got)
	}
}
