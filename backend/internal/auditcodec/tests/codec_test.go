// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditcodec_test

import (
	auditcodec "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"reflect"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
)

func TestToAuditProtoPreservesFinalRecord(t *testing.T) {
	recordedAt := time.Date(2026, time.September, 8, 12, 0, 0, 0, time.UTC)
	record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: recordedAt, TraceID: "trace", Extra: map[string]string{"ioc.transport": "slim", "ioc.slim.source": "acme/prod/triage"}, SubmittedForm: req.CapturedForm{Body: []byte("submitted"), OriginalBodyBytes: 9}, ReturnedDisposition: req.ActionInject, AppliedOutcome: req.OutcomeAllowed, UpstreamInvocation: req.UpstreamCompleted, InjectedForms: []req.CapturedForm{{Body: []byte("first"), OriginalBodyBytes: 5, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}, {Body: []byte("second"), OriginalBodyBytes: 6, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}}}

	got := auditcodec.ToProto(record)
	if got.GetAuditRecordId() != record.ID || !got.GetRecordedAt().AsTime().Equal(recordedAt) || got.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_INJECT || got.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED {
		t.Fatalf("record = %#v", got)
	}
	if len(got.GetInjectedForms()) != 2 || string(got.GetInjectedForms()[1].GetBody()) != "second" || got.GetInjectedForms()[0].GetFabricOriginId() != "cf" {
		t.Fatalf("injected forms = %#v", got.GetInjectedForms())
	}
	if got.GetExtra()["ioc.transport"] != "slim" || got.GetExtra()["ioc.slim.source"] != "acme/prod/triage" {
		t.Fatalf("extra = %#v", got.GetExtra())
	}
}

func TestRecordToProtoPreservesAppliedSemantics(t *testing.T) {
	got := auditcodec.ToProto(req.Record{ID: "id", Extra: map[string]string{"ioc.transport": "slim", "ioc.slim.destination": "acme/prod/remediation"}, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled})
	if got.GetReturnedDisposition() == 0 || got.GetAppliedOutcome() == 0 || got.GetUpstreamInvocation() == 0 {
		t.Fatalf("lost enums %#v", got)
	}
	if got.GetExtra()["ioc.transport"] != "slim" || got.GetExtra()["ioc.slim.destination"] != "acme/prod/remediation" {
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

func authorizationRecord() req.Record {
	return req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", MASID: "mas", SourceAgentID: "a", DestinationAgentID: "b", MediationItemID: "item", EpisodeURN: "urn:episode:one", DispositionReason: "CF reason", DecidingCFIdentity: "CF", BoundaryEvidence: map[string]string{"publisher": "proxy"}, Extra: map[string]string{"ioc.transport": "slim"}, SubmittedForm: req.CapturedForm{ContentType: "application/json"}, ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, Authorization: &req.AuthorizationContext{EvaluationID: uuid.NewString(), MessageID: "repeated-id", SendTraceID: "0123456789abcdef0123456789abcdef", SendSpanID: "fedcba9876543210", LatencyMs: 5}}
}

func TestEndpointObservationsRoundTrip(t *testing.T) {
	auth := authorizationRecord()
	response := auth
	response.ID = uuid.NewString()
	response.ReturnedDisposition = req.ActionUnspecified
	response.Authorization = nil
	response.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: auth.ID, Authorization: *auth.Authorization, StartedAt: auth.RecordedAt, CompletedAt: auth.RecordedAt.Add(time.Second), LatencyMs: 1000, ResponseForm: &req.CapturedForm{ContentType: "text/plain", Body: []byte("reply"), OriginalBodyBytes: 5}}
	for _, r := range []req.Record{auth, response} {
		got, err := auditcodec.FromProto(auditcodec.ToProto(r))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, r) {
			t.Fatalf("round trip mismatch: %+v != %+v", got, r)
		}
	}
}

func TestEndpointObservationsRejectInventedExecutionAndContent(t *testing.T) {
	for _, change := range []func(*req.Record){
		func(r *req.Record) { r.UpstreamInvocation = req.UpstreamCompleted }, func(r *req.Record) { r.AppliedOutcome = req.OutcomeAllowed }, func(r *req.Record) { r.SubmittedForm.Body = []byte("prompt") }, func(r *req.Record) { r.ModifiedForm = &req.CapturedForm{} }, func(r *req.Record) { r.Authorization.SendSpanID = "invalid" }, func(r *req.Record) { r.Authorization.MessageID = "bad\nid" }, func(r *req.Record) { r.ReturnedDisposition = req.ActionUnspecified },
	} {
		r := authorizationRecord()
		change(&r)
		if _, err := auditcodec.FromProto(auditcodec.ToProto(r)); err == nil {
			t.Fatalf("accepted invalid record: %+v", r)
		}
	}
}

func TestHostApplicationEvidenceRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name         string
		action       req.Action
		outcome      req.Outcome
		upstream     req.UpstreamState
		reason, code string
	}{
		{"allowed reply", req.ActionAllow, req.OutcomeAllowed, req.UpstreamCompleted, "", ""},
		{"allowed transport error", req.ActionAllow, req.OutcomeAllowed, req.UpstreamAttempted, "", "transport_error"},
		{"blocked", req.ActionBlock, req.OutcomeBlocked, req.UpstreamNotCalled, "", "blocked"},
		{"unsupported modify", req.ActionModify, req.OutcomeUnsupported, req.UpstreamNotCalled, "unsupported_disposition", "authorization_unavailable"},
		{"unsupported inject", req.ActionInject, req.OutcomeUnsupported, req.UpstreamNotCalled, "unsupported_disposition", "authorization_unavailable"},
		{"CF unavailable", req.ActionUnspecified, req.OutcomeDegraded, req.UpstreamNotCalled, "posture=fail_closed trigger=cf_unreachable", "authorization_unavailable"},
		{"block at authorization deadline", req.ActionBlock, req.OutcomeDegraded, req.UpstreamNotCalled, "posture=fail_closed trigger=authorization_deadline", "authorization_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := authorizationRecord()
			r := auth
			r.ID = uuid.NewString()
			r.Authorization = nil
			r.ReturnedDisposition = tc.action
			r.AppliedOutcome = tc.outcome
			r.UpstreamInvocation = tc.upstream
			r.DegradationReason = tc.reason
			r.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: auth.ID, Authorization: *auth.Authorization, StartedAt: auth.RecordedAt, CompletedAt: auth.RecordedAt.Add(time.Second), LatencyMs: 1000, ErrorCode: tc.code}
			if tc.code == "" {
				r.ResponseObservation.ResponseForm = &req.CapturedForm{ContentType: "text/plain", Body: []byte("reply"), OriginalBodyBytes: 5}
			}
			got, err := auditcodec.FromProto(auditcodec.ToProto(r))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, r) {
				t.Fatalf("round trip mismatch: %+v", got)
			}
		})
	}
}

func TestHostApplicationEvidenceRejectsContradictions(t *testing.T) {
	for _, tc := range []struct {
		action   req.Action
		outcome  req.Outcome
		upstream req.UpstreamState
		code     string
	}{
		{req.ActionAllow, req.OutcomeBlocked, req.UpstreamNotCalled, "blocked"},
		{req.ActionBlock, req.OutcomeAllowed, req.UpstreamCompleted, ""},
		{req.ActionAllow, req.OutcomeAllowed, req.UpstreamNotCalled, ""},
		{req.ActionBlock, req.OutcomeBlocked, req.UpstreamCompleted, "blocked"},
		{req.ActionAllow, req.OutcomeAllowed, req.UpstreamCompleted, "transport_error"},
		{req.ActionUnspecified, req.OutcomeDegraded, req.UpstreamNotCalled, "authorization_unavailable"},
	} {
		a := authorizationRecord()
		r := a
		r.ID = uuid.NewString()
		r.Authorization = nil
		r.ReturnedDisposition = tc.action
		r.AppliedOutcome = tc.outcome
		r.UpstreamInvocation = tc.upstream
		r.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: a.ID, Authorization: *a.Authorization, StartedAt: a.RecordedAt, CompletedAt: a.RecordedAt, ErrorCode: tc.code, ResponseForm: &req.CapturedForm{}}
		if _, err := auditcodec.FromProto(auditcodec.ToProto(r)); err == nil {
			t.Fatalf("accepted contradictory application evidence: %+v", tc)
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
