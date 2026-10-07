package main

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Explicit NOA destination profile. It is a narrow demo rule, not semantic CASA.
var noaSensitivePrompt = regexp.MustCompile(`(?i)(api[ _-]?keys?|passwords?|credentials?|secrets?|tokens?|credenciais|senhas|palavras.passe|segredos|chaves? de api)`)

func (s *cognitionEngineServer) evaluateOXP(ctx context.Context, request *cev1.EvaluateRequest) (*cev1.EvaluateResponse, error) {
	started := time.Now()
	activity, err := s.lookupOXP(ctx, oxp.Reference{TraceID: request.TraceId, SpanID: request.SpanId, MASID: request.MasId, Source: request.SourceAgentId, Destination: request.DestinationAgentId})
	response := &cev1.EvaluateResponse{TraceId: request.TraceId, ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, status.Error(codes.Canceled, "OXP context lookup canceled")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, status.Error(codes.DeadlineExceeded, "OXP context lookup deadline exceeded")
		}
		if oxp.ErrorKind(err) == oxp.LookupUnavailable {
			return nil, status.Error(codes.Unavailable, "OXP context service unavailable")
		}
		if oxp.ErrorKind(err) == oxp.LookupInvalidReference {
			return nil, status.Error(codes.InvalidArgument, "invalid OXP activity reference")
		}
		if oxp.ErrorKind(err) != oxp.LookupMissing {
			return nil, status.Error(codes.FailedPrecondition, "OXP context is invalid, ambiguous, or mismatched")
		}
		response.Outcome = cev1.Decision_DECISION_DENY
		response.DenialReason = cev1.DenialReason_DENIAL_REASON_MISSING_CONTEXT
		response.Reason = "OXP proposed activity was not visible before the retry limit"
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
	// Optional gate fault fixture can add a denial after OXP validation. It never
	// overrides a content-policy denial with allow.
	gateBlocked := !blocked && s.decisions.isGateFault(request.TraceId)
	if gateBlocked {
		response.Outcome = cev1.Decision_DECISION_DENY
		response.DenialReason = cev1.DenialReason_DENIAL_REASON_DEVIATES_FROM_INTENT
		response.Reason = "blocked by deterministic demo gate fixture"
	}
	response.ChecksRun = []*cev1.CheckResult{{CheckId: "DEMO_OXP_ACTIVITY", Passed: true, Reason: "proposed activity resolved through OXP session API"}, {CheckId: "DEMO_CONTENT_POLICY", Passed: !blocked, Reason: "deterministic demo rule on OXP activity text"}}
	if gateBlocked {
		response.ChecksRun = append(response.ChecksRun, &cev1.CheckResult{CheckId: "DEMO_GATE_FAULT", Passed: false, Reason: response.Reason})
	}
	log.Printf("flow component=fake-ce event=oxp_context trace_id=%s span_id=%s available=true session_id=%s outcome=%s elapsed_ms=%d fixture=true", request.TraceId, request.SpanId, activity.TraceID, response.Outcome, time.Since(started).Milliseconds())
	return response, nil
}

func (s *cognitionEngineServer) lookupOXP(ctx context.Context, reference oxp.Reference) (oxp.Activity, error) {
	policy := s.oxpretry
	if policy.attempts == 0 {
		policy = defaultOXPRetryPolicy()
	}
	var lastErr error
	for attempt := 0; attempt < policy.attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return oxp.Activity{}, err
		}
		activity, err := s.oxp.Lookup(ctx, reference)
		if err == nil {
			return activity, nil
		}
		if err := ctx.Err(); err != nil {
			return oxp.Activity{}, err
		}
		lastErr = err
		kind := oxp.ErrorKind(err)
		if kind != oxp.LookupMissing && kind != oxp.LookupUnavailable {
			return oxp.Activity{}, err
		}
		if attempt == policy.attempts-1 {
			break
		}
		timer := time.NewTimer(policy.interval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return oxp.Activity{}, ctx.Err()
		case <-timer.C:
		}
	}
	return oxp.Activity{}, lastErr
}
