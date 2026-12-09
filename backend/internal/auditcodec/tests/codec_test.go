// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditcodec_test

import (
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	api "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/protobuf/proto"
)

func TestToAuditProtoPreservesFinalRecord(t *testing.T) {
	recordedAt := time.Date(2026, time.September, 8, 12, 0, 0, 0, time.UTC)
	record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: recordedAt, TraceID: "trace", Extra: map[string]string{"ioc.transport": "http", "ioc.observe.message_id": "message-7"}, SubmittedForm: req.CapturedForm{Body: []byte("submitted"), OriginalBodyBytes: 9}, ReturnedDisposition: req.ActionInject, AppliedOutcome: req.OutcomeAllowed, UpstreamInvocation: req.UpstreamCompleted, InjectedForms: []req.CapturedForm{{Body: []byte("first"), OriginalBodyBytes: 5, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}, {Body: []byte("second"), OriginalBodyBytes: 6, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}}}

	got := auditcodec.ToProto(record)
	if got.GetAuditRecordId() != record.ID || !got.GetRecordedAt().AsTime().Equal(recordedAt) || got.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_INJECT || got.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED {
		t.Fatalf("record = %#v", got)
	}
	if len(got.GetInjectedForms()) != 2 || string(got.GetInjectedForms()[1].GetBody()) != "second" || got.GetInjectedForms()[0].GetFabricOriginId() != "cf" {
		t.Fatalf("injected forms = %#v", got.GetInjectedForms())
	}
	if got.GetExtra()["ioc.transport"] != "http" || got.GetExtra()["ioc.observe.message_id"] != "message-7" {
		t.Fatalf("extra = %#v", got.GetExtra())
	}
}

func TestAuditRoutingFieldsPreserveWirePresence(t *testing.T) {
	for _, tc := range []struct {
		name, legacy string
		destination  *string
		direction    *api.Direction
		conflict     bool
	}{
		{name: "legacy", legacy: "target"},
		{name: "generic only", destination: new("target")},
		{name: "dual request", legacy: "target", destination: new("target"), direction: api.Direction_DIRECTION_REQUEST.Enum()},
		{name: "observed response", legacy: "target", destination: new("target"), direction: api.Direction_DIRECTION_RESPONSE.Enum()},
		{name: "explicit zero", legacy: "target", direction: api.Direction_DIRECTION_UNSPECIFIED.Enum()},
		{name: "conflicting destinations", legacy: "other", destination: new("target"), conflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := auditcodec.ToProto(req.Record{ID: uuid.NewString(), RecordedAt: time.Now(), TraceID: "trace", ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled})
			wire.DestinationAgentId, wire.DestinationId, wire.Direction = tc.legacy, tc.destination, tc.direction
			domain, err := auditcodec.FromProto(wire)
			if tc.conflict {
				if err == nil {
					t.Fatal("accepted conflicting destinations")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if restored := auditcodec.ToProto(domain); !proto.Equal(wire, restored) {
				t.Fatalf("audit metadata changed on replay: %v", restored)
			}
		})
	}
}

func TestRecordToProtoPreservesAppliedSemantics(t *testing.T) {
	got := auditcodec.ToProto(req.Record{ID: "id", Extra: map[string]string{"ioc.transport": "http", "ioc.observe.message_id": "message-7"}, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled})
	if got.GetReturnedDisposition() == 0 || got.GetAppliedOutcome() == 0 || got.GetUpstreamInvocation() == 0 {
		t.Fatalf("lost enums %#v", got)
	}
	if got.GetExtra()["ioc.transport"] != "http" || got.GetExtra()["ioc.observe.message_id"] != "message-7" {
		t.Fatalf("extra = %#v", got.GetExtra())
	}
}

func TestFinalLifecycleEvidence(t *testing.T) {
	for _, tt := range []struct {
		name     string
		action   req.Action
		outcome  req.Outcome
		upstream req.UpstreamState
		reason   string
		valid    bool
	}{
		{"local rejection after allow", req.ActionAllow, req.OutcomeDegraded, req.UpstreamNotCalled, "local_validation", true},
		{"cancellation after allow", req.ActionAllow, req.OutcomeDegraded, req.UpstreamNotCalled, "canceled_before_upstream", true},
		{"unexplained allow without forwarding", req.ActionAllow, req.OutcomeAllowed, req.UpstreamNotCalled, "", false},
		{"arbitrary degraded allow", req.ActionAllow, req.OutcomeDegraded, req.UpstreamNotCalled, "anything", false},
		{"local rejection forwarded", req.ActionAllow, req.OutcomeDegraded, req.UpstreamAttempted, "local_validation", false},
		{"cancellation completed", req.ActionUnspecified, req.OutcomeDegraded, req.UpstreamCompleted, "canceled_before_upstream", false},
		{"unsupported forwarded", req.ActionModify, req.OutcomeUnsupported, req.UpstreamAttempted, "", false},
		{"blocked without block", req.ActionModify, req.OutcomeBlocked, req.UpstreamNotCalled, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: time.Now(), TraceID: "trace", ReturnedDisposition: tt.action, AppliedOutcome: tt.outcome, UpstreamInvocation: tt.upstream, DegradationReason: tt.reason}
			_, err := auditcodec.FromProto(auditcodec.ToProto(record))
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v err=%v", tt.valid, err)
			}
		})
	}
}

func TestActivityReferenceRoundTripAndLegacyRecord(t *testing.T) {
	for _, span := range []string{"", "0123456789abcdef"} {
		record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: time.Now(), TraceID: "0123456789abcdef0123456789abcdef", SpanID: span, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled}
		got, err := auditcodec.FromProto(auditcodec.ToProto(record))
		if err != nil || got.TraceID != record.TraceID || got.SpanID != span {
			t.Fatalf("record=%#v err=%v", got, err)
		}
	}
}

func TestRetiredObservationVariantsAreNotReinterpretedAsHTTPRecords(t *testing.T) {
	for _, response := range []bool{false, true} {
		record := auditcodec.ToProto(req.Record{ID: uuid.NewString(), RecordedAt: time.Now(), TraceID: "0123456789abcdef0123456789abcdef", ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeAllowed, UpstreamInvocation: req.UpstreamCompleted})
		if response {
			record.Observation = &api.AuditRecord_ResponseObservation{ResponseObservation: &api.ResponseObservation{}}
		} else {
			record.Observation = &api.AuditRecord_Authorization{Authorization: &api.AuthorizationContext{}}
		}
		if _, err := auditcodec.FromProto(record); err == nil {
			t.Fatal("retired observation accepted as a current HTTP record")
		}
	}
}

func TestUnreferencedLocalRejectionCanBeAuditedWithoutSyntheticTrace(t *testing.T) {
	record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: time.Now(), ReturnedDisposition: req.ActionUnspecified, AppliedOutcome: req.OutcomeDegraded, UpstreamInvocation: req.UpstreamNotCalled, DegradationReason: "local_validation"}
	got, err := auditcodec.FromProto(auditcodec.ToProto(record))
	if err != nil || got.TraceID != "" || got.SpanID != "" {
		t.Fatalf("unreferenced rejection lost: %v", err)
	}
	for _, change := range []func(*req.Record){
		func(r *req.Record) { r.ReturnedDisposition = req.ActionAllow },
		func(r *req.Record) { r.UpstreamInvocation = req.UpstreamCompleted },
		func(r *req.Record) { r.DegradationReason = "canceled_before_upstream" },
		func(r *req.Record) { r.SpanID = "00123456789abcde" },
		func(r *req.Record) { r.TraceID = " " },
	} {
		invalid := record
		change(&invalid)
		if _, err := auditcodec.FromProto(auditcodec.ToProto(invalid)); err == nil {
			t.Fatal("missing trace accepted outside strict local rejection")
		}
	}
}

func TestBoundaryEvidenceSurvivesCFNRoundTrip(t *testing.T) {
	record := req.Record{ID: uuid.NewString(), RecordedAt: time.Now(), TraceID: "0123456789abcdef0123456789abcdef", SpanID: "3333333333333333", ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeAllowed, UpstreamInvocation: req.UpstreamCompleted, BoundaryEvidence: map[string]string{"producer": "envoy_boundary", "export_outcome": "accepted", "transport_traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}}
	decoded, err := auditcodec.FromProto(auditcodec.ToProto(record))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.BoundaryEvidence["producer"] != "envoy_boundary" || decoded.BoundaryEvidence["transport_traceparent"] != record.BoundaryEvidence["transport_traceparent"] || decoded.SpanID != "3333333333333333" {
		t.Fatalf("publication evidence lost: %+v", decoded)
	}
}
