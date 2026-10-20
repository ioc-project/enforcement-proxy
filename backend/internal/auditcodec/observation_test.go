package auditcodec

import (
	"reflect"
	"testing"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
)

func authorizationRecord() req.Record {
	return req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", MASID: "mas", SourceAgentID: "a", DestinationAgentID: "b", SubmittedForm: req.CapturedForm{ContentType: "application/json"}, ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, Authorization: &req.AuthorizationContext{EvaluationID: uuid.NewString(), MessageID: "repeated-id", SendTraceID: "0123456789abcdef0123456789abcdef", SendSpanID: "fedcba9876543210", LatencyMs: 5}}
}

func TestEndpointObservationsRoundTrip(t *testing.T) {
	auth := authorizationRecord()
	response := auth
	response.ID = uuid.NewString()
	response.ReturnedDisposition = req.ActionUnspecified
	response.Authorization = nil
	response.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: auth.ID, Authorization: *auth.Authorization, StartedAt: auth.RecordedAt, CompletedAt: auth.RecordedAt.Add(time.Second), LatencyMs: 1000, ResponseForm: &req.CapturedForm{ContentType: "text/plain", Body: []byte("reply"), OriginalBodyBytes: 5}}
	for _, r := range []req.Record{auth, response} {
		got, err := FromProto(ToProto(r))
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
		if _, err := FromProto(ToProto(r)); err == nil {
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
			got, err := FromProto(ToProto(r))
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
		if _, err := FromProto(ToProto(r)); err == nil {
			t.Fatalf("accepted contradictory application evidence: %+v", tc)
		}
	}
}
