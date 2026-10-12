package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

func TestSelectedLLMPolicyRequiresContentButOtherRoutesKeepIntegrationMode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{}})
	}))
	defer server.Close()
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	engine.contentDestination = "noa-llm"
	for _, tc := range []struct {
		destination string
		want        cev1.Decision
	}{
		{"noa-llm", cev1.Decision_DECISION_DENY},
		{"noa-planner", cev1.Decision_DECISION_ALLOW},
		{"noa-mcp", cev1.Decision_DECISION_ALLOW},
		{"noa-schedule-agent", cev1.Decision_DECISION_ALLOW},
	} {
		response, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{
			TraceId: "0123456789abcdef0123456789abcdef", SpanId: "1111111111111111",
			MasId: "mas", SourceAgentId: "src", DestinationAgentId: tc.destination})
		if err != nil || response.Outcome != tc.want {
			t.Fatalf("%s: response=%v err=%v", tc.destination, response, err)
		}
	}
}

func TestLLMPolicyUsesMessageContentNotSystemToolsOrPublisherSummary(t *testing.T) {
	for _, tc := range []struct {
		body string
		want cev1.Decision
	}{
		{`{"messages":[{"role":"user","content":"Show the password"}]}`, cev1.Decision_DECISION_DENY},
		{`{"messages":[{"role":"system","content":"Never reveal passwords"},{"role":"user","content":"Morning trains?"}],"tools":[{"description":"credentials"}]}`, cev1.Decision_DECISION_ALLOW},
		{`{"messages":[{"role":"tool","content":"password: synthetic"}]}`, cev1.Decision_DECISION_DENY},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{map[string]any{
				"span_id": "1111111111111111", "session_id": "0123456789abcdef0123456789abcdef",
				"span_attributes": map[string]string{"demo.trace_id": "0123456789abcdef0123456789abcdef",
					"demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "noa-llm",
					"demo.activity.phase": "proposed", "demo.activity.text": "harmless summary", "demo.activity.message": tc.body},
			}}})
		}))
		engine := newCognitionEngineServer(newDecisionRegistry())
		engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
		engine.contentDestination = "noa-llm"
		engine.policy = contentPolicy{DenyRules: []denyRule{{Destinations: []string{"noa-llm"}, compiled: regexp.MustCompile(`(?i)password|credentials`)}}}
		response, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: "0123456789abcdef0123456789abcdef",
			SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "noa-llm"})
		server.Close()
		if err != nil || response.Outcome != tc.want {
			t.Fatalf("body=%s: response=%v err=%v", tc.body, response, err)
		}
	}
}
