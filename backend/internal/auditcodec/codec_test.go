package auditcodec

import (
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func TestToAuditProtoPreservesFinalRecord(t *testing.T) {
	recordedAt := time.Date(2026, time.September, 8, 12, 0, 0, 0, time.UTC)
	record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: recordedAt, TraceID: "trace", Extra: map[string]string{"ioc.transport": "slim", "ioc.slim.source": "acme/prod/triage"}, SubmittedForm: req.CapturedForm{Body: []byte("submitted"), OriginalBodyBytes: 9}, ReturnedDisposition: req.ActionInject, AppliedOutcome: req.OutcomeAllowed, UpstreamInvocation: req.UpstreamCompleted, InjectedForms: []req.CapturedForm{{Body: []byte("first"), OriginalBodyBytes: 5, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}, {Body: []byte("second"), OriginalBodyBytes: 6, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}}}

	got := ToProto(record)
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
	got := ToProto(req.Record{ID: "id", Extra: map[string]string{"ioc.transport": "slim", "ioc.slim.destination": "acme/prod/remediation"}, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled})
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
			_, err := FromProto(ToProto(record))
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v err=%v", tt.valid, err)
			}
		})
	}
}

func TestActivityReferenceRoundTripAndLegacyRecord(t *testing.T) {
	for _, span := range []string{"", "0123456789abcdef"} {
		record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: time.Now(), TraceID: "0123456789abcdef0123456789abcdef", SpanID: span, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled}
		got, err := FromProto(ToProto(record))
		if err != nil || got.TraceID != record.TraceID || got.SpanID != span {
			t.Fatalf("record=%#v err=%v", got, err)
		}
	}
}

func TestUnreferencedLocalRejectionCanBeAuditedWithoutSyntheticTrace(t *testing.T) {
	record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: time.Now(), ReturnedDisposition: req.ActionUnspecified, AppliedOutcome: req.OutcomeDegraded, UpstreamInvocation: req.UpstreamNotCalled, DegradationReason: "local_validation"}
	got, err := FromProto(ToProto(record))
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
		if _, err := FromProto(ToProto(invalid)); err == nil {
			t.Fatal("missing trace accepted outside strict local rejection")
		}
	}
}
