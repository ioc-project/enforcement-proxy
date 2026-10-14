package main

import (
	"context"
	"log"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type engine struct {
	cev1.UnimplementedCognitionEngineServer
	policy policy
	masID  func() (string, error)
	store  *storeClient
}

func (s *engine) Evaluate(ctx context.Context, r *cev1.EvaluateRequest) (*cev1.EvaluateResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if r == nil || !validID(r.TraceId, 32) || !validID(r.SpanId, 16) || r.MasId == "" || r.SourceAgentId == "" || r.DestinationAgentId == "" {
		return nil, status.Error(codes.InvalidArgument, "valid trace/span pair and MAS/source/destination identities required")
	}
	mas, err := s.masID()
	if err != nil || mas == "" {
		return nil, status.Error(codes.Unavailable, "configured MAS identity unavailable")
	}
	selected := s.policy.decide(r)
	if r.MasId != mas {
		selected = rule{ID: "MAS_SCOPE", Effect: "DENY", Reason: "MAS is outside this CE's configured scope"}
	}
	out := &cev1.EvaluateResponse{TraceId: r.TraceId, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Outcome: cev1.Decision_DECISION_ALLOW, Reason: selected.Reason, ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC, ChecksRun: []*cev1.CheckResult{{CheckId: selected.ID, Passed: selected.Effect == "ALLOW", Reason: selected.Reason}}}
	if selected.Effect == "DENY" {
		out.Outcome = cev1.Decision_DECISION_DENY
		out.DenialReason = cev1.DenialReason_DENIAL_REASON_DEVIATES_FROM_INTENT
	}
	// Findings are historical context, not the held message. This profile always
	// reports atomic context and never infers native session.id from trace_id.
	// A scoped CE must not read or write another MAS's findings. Out-of-scope
	// denial is logged here and by CF, without touching that MAS's Store scope.
	if s.store != nil && r.MasId == mas {
		if err := s.store.read(ctx, r); err != nil {
			if ctx.Err() != nil {
				return nil, status.FromContextError(ctx.Err()).Err()
			}
			log.Printf("Cognition Store read failed: %v", err)
			return nil, status.Error(codes.Unavailable, "Cognition Store read failed")
		}
		if err := s.store.write(ctx, r, out, selected.ID); err != nil {
			if ctx.Err() != nil {
				return nil, status.FromContextError(ctx.Err()).Err()
			}
			log.Printf("Cognition Store write failed: %v", err)
			return nil, status.Error(codes.Unavailable, "Cognition Store write failed")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	log.Printf("decision trace=%s span=%s source=%s destination=%s outcome=%s rule=%s profile=reference-policy", r.TraceId, r.SpanId, r.SourceAgentId, r.DestinationAgentId, out.Outcome, selected.ID)
	return out, nil
}
func (s *engine) GetInfo(context.Context, *cev1.GetInfoRequest) (*cev1.GetInfoResponse, error) {
	ids := []string{"MAS_SCOPE", "DEFAULT_DENY"}
	for _, r := range s.policy.Rules {
		ids = append(ids, r.ID)
	}
	return &cev1.GetInfoResponse{CeType: "CASA", Version: "reference-v1", EnabledChecks: ids, MatcherStrategy: "exact-identity-policy; content-not-evaluated"}, nil
}
