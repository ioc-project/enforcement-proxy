// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package mediation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestEnforcementExtra(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   Metadata
		want map[string]string
	}{
		{
			name: "no transport and no adapter keys yields nil rather than an empty map",
			in:   Metadata{MASID: "mas"},
			want: nil,
		},
		{
			name: "transport alone",
			in:   Metadata{Transport: cf.TransportHTTP},
			want: map[string]string{cf.KeyTransport: cf.TransportHTTP},
		},
		{
			name: "adapter keys merge with the transport the core owns",
			in: Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
				cf.KeySLIMSource:      "acme/prod/triage",
				cf.KeySLIMDestination: "acme/prod/remediation",
			}},
			want: map[string]string{
				cf.KeyTransport:       cf.TransportSLIM,
				cf.KeySLIMSource:      "acme/prod/triage",
				cf.KeySLIMDestination: "acme/prod/remediation",
			},
		},
		{
			name: "an adapter cannot override the transport discriminator",
			in:   Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{cf.KeyTransport: cf.TransportHTTP}},
			want: map[string]string{cf.KeyTransport: cf.TransportSLIM},
		},
		{
			name: "blank values are omitted rather than sent empty",
			in: Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
				cf.KeySLIMChannel: "",
				cf.KeySLIMSource:  "acme/prod/triage",
			}},
			want: map[string]string{cf.KeyTransport: cf.TransportSLIM, cf.KeySLIMSource: "acme/prod/triage"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.enforcementExtra(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestItemKindDerivedFromCanonicalMetadata(t *testing.T) {
	for _, kind := range []string{cf.ItemKindL9Message, cf.ItemKindToolCall} {
		m := Metadata{Transport: cf.TransportHTTP, ItemKind: kind, Extra: map[string]string{cf.KeyItemKind: "spoofed"}}
		if got := m.enforcementExtra()[cf.KeyItemKind]; got != kind {
			t.Fatalf("kind=%q got=%q", kind, got)
		}
		if m.Extra[cf.KeyItemKind] != "spoofed" {
			t.Fatal("input metadata mutated")
		}
	}
	// Protocol-specific audit labels remain separate from CF's semantic registry.
	m := Metadata{Transport: cf.TransportSLIM, ItemKind: "mcp.tool_call", Extra: map[string]string{cf.KeyItemKind: cf.ItemKindToolCall}}
	if got := m.enforcementExtra()[cf.KeyItemKind]; got != cf.ItemKindToolCall {
		t.Fatalf("protocol label overwrote semantic kind: %q", got)
	}
}

// Whatever the core builds must survive the CF client's registry check, or the
// two halves of ADR 0031 have drifted apart.
func TestEnforcementExtraOnlyEmitsRegisteredKeys(t *testing.T) {
	extra := Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
		cf.KeySLIMSource:      "acme/prod/triage",
		cf.KeySLIMDestination: "acme/prod/remediation",
		cf.KeySLIMSessionID:   "session-7",
		cf.KeySLIMChannel:     "acme/prod/incident-42",
		cf.KeyL9EpisodeURN:    "urn:l9:episode:abc",
		cf.KeyItemKind:        cf.ItemKindToolCall,
	}}.enforcementExtra()
	for key := range extra {
		if !cf.IsRegisteredKey(key) {
			t.Fatalf("core emitted unregistered key %q", key)
		}
	}
}

func TestActivityReferencePreservesProtocolSpan(t *testing.T) {
	ctx := propagation.TraceContext{}.Extract(context.Background(), propagation.MapCarrier{"traceparent": "00-0123456789abcdef0123456789abcdef-1111111111111111-01"})
	for _, span := range []string{"2222222222222222", "3333333333333333"} {
		traceID, spanID, err := ActivityReference(ctx, map[string]any{"traceparent": "00-0123456789abcdef0123456789abcdef-" + span + "-01"})
		if err != nil || traceID != input().TraceID || spanID != span {
			t.Fatalf("trace=%s span=%s err=%v", traceID, spanID, err)
		}
	}
	_, spanID, err := ActivityReference(ctx, nil)
	if err != nil || spanID != "1111111111111111" {
		t.Fatalf("transport context lost: span=%s err=%v", spanID, err)
	}
	for _, carrier := range []any{"", "bad", 42, "00-0123456789abcdef0123456789abcdef-0000000000000000-01"} {
		if _, _, err := ActivityReference(ctx, map[string]any{"traceparent": carrier}); err == nil {
			t.Fatalf("invalid carrier %v fell back to transport", carrier)
		}
	}
}

func TestInvalidActivityCannotReachCFUnderEitherPosture(t *testing.T) {
	for _, posture := range []FailurePosture{FailClosed, FailOpen} {
		for _, mutate := range []func(*Input){
			func(in *Input) { in.SpanID = "" },
			func(in *Input) { in.SpanID = "0000000000000000" },
			func(in *Input) { in.TraceID = "wrong" },
			func(in *Input) { in.Metadata.SourceAgentID = "" },
		} {
			in := input()
			mutate(&in)
			client := &fakeCF{action: req.ActionAllow}
			decision, err := (Service{CF: client, Store: &memoryStore{}, FailurePosture: posture}).Mediate(context.Background(), in)
			if !errors.Is(err, ErrInvalidInput) || decision.Allow || client.got.MASID != "" || decision.Record.UpstreamInvocation != req.UpstreamNotCalled {
				t.Fatalf("invalid input admitted: %+v err=%v CF=%+v", decision, err, client.got)
			}
		}
	}
}

func TestActivityFailOpenOnlyForAvailability(t *testing.T) {
	for _, code := range []codes.Code{codes.InvalidArgument, codes.FailedPrecondition, codes.NotFound, codes.PermissionDenied, codes.Unauthenticated, codes.Internal, codes.Unknown, codes.Canceled, codes.Unavailable, codes.DeadlineExceeded} {
		t.Run(code.String(), func(t *testing.T) {
			client := &fakeCF{err: status.Error(code, "CF error")}
			decision, err := (Service{CF: client, Store: &memoryStore{}, FailurePosture: FailOpen}).Mediate(context.Background(), input())
			allow := code == codes.Unavailable || code == codes.DeadlineExceeded
			if decision.Allow != allow || (allow && err != nil) || (!allow && status.Code(err) != code) {
				t.Fatalf("decision=%+v err=%v", decision, err)
			}
		})
	}
}
