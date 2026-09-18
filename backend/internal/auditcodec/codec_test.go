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
