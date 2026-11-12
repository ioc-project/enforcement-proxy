// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package mediation_test

import (
	"context"
	"errors"
	mediation "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"

	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"

	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestActivityReferencePreservesProtocolSpan(t *testing.T) {
	ctx := propagation.TraceContext{}.Extract(context.Background(), propagation.MapCarrier{"traceparent": "00-0123456789abcdef0123456789abcdef-1111111111111111-01"})
	for _, span := range []string{"2222222222222222", "3333333333333333"} {
		traceID, spanID, err := mediation.ActivityReference(ctx, map[string]any{"traceparent": "00-0123456789abcdef0123456789abcdef-" + span + "-01"})
		if err != nil || traceID != input().TraceID || spanID != span {
			t.Fatalf("trace=%s span=%s err=%v", traceID, spanID, err)
		}
	}
	_, spanID, err := mediation.ActivityReference(ctx, nil)
	if err != nil || spanID != "1111111111111111" {
		t.Fatalf("transport context lost: span=%s err=%v", spanID, err)
	}
	for _, carrier := range []any{"", "bad", 42, "00-0123456789abcdef0123456789abcdef-0000000000000000-01"} {
		if _, _, err := mediation.ActivityReference(ctx, map[string]any{"traceparent": carrier}); err == nil {
			t.Fatalf("invalid carrier %v fell back to transport", carrier)
		}
	}
}

func TestInvalidActivityCannotReachCFUnderEitherPosture(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		for _, mutate := range []func(*mediation.Input){
			func(in *mediation.Input) { in.SpanID = "" },
			func(in *mediation.Input) { in.SpanID = "0000000000000000" },
			func(in *mediation.Input) { in.TraceID = "wrong" },
			func(in *mediation.Input) { in.Metadata.SourceAgentID = "" },
		} {
			in := input()
			mutate(&in)
			client := &fakeCF{action: req.ActionAllow}
			decision, err := (mediation.Service{CF: client, Store: &memoryStore{}, FailurePosture: posture}).Mediate(context.Background(), in)
			if !errors.Is(err, mediation.ErrInvalidInput) || decision.Allow || client.got.MASID != "" || decision.Record.UpstreamInvocation != req.UpstreamNotCalled {
				t.Fatalf("invalid input admitted: %+v err=%v CF=%+v", decision, err, client.got)
			}
		}
	}
}

func TestActivityFailOpenOnlyForAvailability(t *testing.T) {
	for _, code := range []codes.Code{codes.InvalidArgument, codes.FailedPrecondition, codes.NotFound, codes.PermissionDenied, codes.Unauthenticated, codes.Internal, codes.Unknown, codes.Canceled, codes.Unavailable, codes.DeadlineExceeded} {
		t.Run(code.String(), func(t *testing.T) {
			client := &fakeCF{err: status.Error(code, "CF error")}
			decision, err := (mediation.Service{CF: client, Store: &memoryStore{}, FailurePosture: mediation.FailOpen}).Mediate(context.Background(), input())
			allow := code == codes.Unavailable || code == codes.DeadlineExceeded
			if decision.Allow != allow || (allow && err != nil) || (!allow && status.Code(err) != code) {
				t.Fatalf("decision=%+v err=%v", decision, err)
			}
		})
	}
}
