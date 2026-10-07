package auditcodec

import (
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
)

func TestAuthorizationRoundTripAndInvariants(t *testing.T) {
	base := req.Record{ID: uuid.NewString(), RecordedAt: time.Now(), TraceID: "trace", ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, Authorization: &req.AuthorizationContext{Point: "sender", EvaluationID: "sender-m", MessageID: "m"}}
	base.SpanID = "0123456789abcdef"
	got, err := FromProto(ToProto(base))
	if err != nil || got.Authorization == nil || *got.Authorization != *base.Authorization || got.UpstreamInvocation != req.UpstreamUnspecified || got.SpanID != base.SpanID {
		t.Fatalf("%+v: %v", got, err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*api.AuditRecord)
	}{
		{"executed", func(r *api.AuditRecord) {
			r.UpstreamInvocation = api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED
		}},
		{"applied", func(r *api.AuditRecord) { r.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED }},
		{"wrong point", func(r *api.AuditRecord) { r.Authorization.Point = "response" }},
		{"missing identity", func(r *api.AuditRecord) { r.Authorization.EvaluationId = "" }},
		{"fabricated sender plaintext", func(r *api.AuditRecord) { r.SubmittedForm.Body = []byte("hidden") }},
		{"unexplained failure", func(r *api.AuditRecord) { r.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED }},
		{"fabricated modification", func(r *api.AuditRecord) { r.ModifiedForm = &api.CapturedForm{} }},
		{"legacy execution still required", func(r *api.AuditRecord) { r.Authorization = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ToProto(base)
			tc.mutate(r)
			if _, err := FromProto(r); err == nil {
				t.Fatal("invalid evidence accepted")
			}
		})
	}
	base.Authorization.Point = "receiver"
	base.SubmittedForm.Body = []byte("verified")
	base.ReturnedDisposition = req.ActionUnspecified
	base.DegradationReason = "posture=fail_closed trigger=cf_timeout"
	if _, err := FromProto(ToProto(base)); err != nil {
		t.Fatal(err)
	}
}
