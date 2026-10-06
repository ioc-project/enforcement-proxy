package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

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
