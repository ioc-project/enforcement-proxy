package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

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
	text := activity.Text
	if s.contentDestination != "" {
		text, err = llmMessageText(activity.Message)
		if err != nil {
			return nil, status.Error(codes.FailedPrecondition, "invalid LLM message evidence")
		}
	}
	blocked := s.policy.denies(request.DestinationAgentId, text)
	if blocked {
		response.Outcome = cev1.Decision_DECISION_DENY
		response.DenialReason = cev1.DenialReason_DENIAL_REASON_DEVIATES_FROM_INTENT
		response.Reason = "blocked by deterministic demo content policy"
	}
	response.ChecksRun = []*cev1.CheckResult{{CheckId: "DEMO_OXP_ACTIVITY", Passed: true, Reason: "proposed activity resolved through OXP session API"}, {CheckId: "DEMO_CONTENT_POLICY", Passed: response.Outcome == cev1.Decision_DECISION_ALLOW, Reason: "deterministic demo rule on OXP activity text"}}
	log.Printf("flow component=fake-ce event=oxp_context trace_id=%s span_id=%s available=true session_id=%s outcome=%s elapsed_ms=%d fixture=true", request.TraceId, request.SpanId, activity.TraceID, response.Outcome, time.Since(started).Milliseconds())
	return response, nil
}

// Match actual conversation content, not system instructions, tool schemas,
// authorization headers or the publisher's optional summary.
func llmMessageText(body json.RawMessage) (string, error) {
	var payload struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", err
	}
	var relevant []json.RawMessage
	for _, message := range payload.Messages {
		var header struct {
			Role string `json:"role"`
		}
		if err := json.Unmarshal(message, &header); err != nil {
			return "", err
		}
		switch header.Role {
		case "user", "assistant", "tool":
			relevant = append(relevant, message)
		case "system", "developer":
		default:
			return "", fmt.Errorf("unsupported LLM role")
		}
	}
	if len(relevant) == 0 {
		return "", fmt.Errorf("missing conversation input")
	}
	text, err := json.Marshal(relevant)
	return string(text), err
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
