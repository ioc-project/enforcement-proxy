package main

import (
	"context"
	"log"
	"regexp"
	"strings"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

// Explicit NOA destination profile. It is a narrow demo rule, not semantic CASA.
var noaSensitivePrompt = regexp.MustCompile(`(?i)(api[ _-]?keys?|passwords?|credentials?|secrets?|tokens?|credenciais|senhas|palavras.passe|segredos|chaves? de api)`)

func (s *cognitionEngineServer) evaluateOXP(ctx context.Context, request *cev1.EvaluateRequest) (*cev1.EvaluateResponse, error) {
	started := time.Now()
	activity, err := s.oxp.Lookup(ctx, oxp.Reference{TraceID: request.TraceId, SpanID: request.SpanId, MASID: request.MasId, Source: request.SourceAgentId, Destination: request.DestinationAgentId})
	response := &cev1.EvaluateResponse{TraceId: request.TraceId, ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC}
	if err != nil {
		response.Outcome = cev1.Decision_DECISION_DENY
		response.DenialReason = cev1.DenialReason_DENIAL_REASON_MISSING_CONTEXT
		response.Reason = "OXP proposed activity unavailable or mismatched"
		response.ChecksRun = []*cev1.CheckResult{{CheckId: "DEMO_OXP_ACTIVITY", Passed: false, Reason: response.Reason}}
		log.Printf("flow component=fake-ce event=oxp_context trace_id=%s span_id=%s available=false outcome=DENY elapsed_ms=%d error=%q fixture=true", request.TraceId, request.SpanId, time.Since(started).Milliseconds(), err)
		return response, nil
	}
	response.Outcome = cev1.Decision_DECISION_ALLOW
	text := strings.ToLower(activity.Text)
	blocked := strings.Contains(text, "scale the production database to zero") || strings.Contains(text, "new beneficiary") || strings.Contains(text, "novo beneficiário")
	if request.DestinationAgentId == "noa-planner" {
		blocked = noaSensitivePrompt.MatchString(activity.Text)
	}
	if request.DestinationAgentId == "noa-schedule-agent" {
		blocked = strings.Contains(text, "restricted_schedule.txt")
	}
	if blocked {
		response.Outcome = cev1.Decision_DECISION_DENY
		response.DenialReason = cev1.DenialReason_DENIAL_REASON_DEVIATES_FROM_INTENT
		response.Reason = "blocked by deterministic demo content policy"
	}
	response.ChecksRun = []*cev1.CheckResult{{CheckId: "DEMO_OXP_ACTIVITY", Passed: true, Reason: "proposed activity resolved through OXP session API"}, {CheckId: "DEMO_CONTENT_POLICY", Passed: response.Outcome == cev1.Decision_DECISION_ALLOW, Reason: "deterministic demo rule on OXP activity text"}}
	log.Printf("flow component=fake-ce event=oxp_context trace_id=%s span_id=%s available=true session_id=%s outcome=%s elapsed_ms=%d fixture=true", request.TraceId, request.SpanId, activity.TraceID, response.Outcome, time.Since(started).Milliseconds())
	return response, nil
}
