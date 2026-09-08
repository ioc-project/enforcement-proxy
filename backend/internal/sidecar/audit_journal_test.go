package sidecar

import (
	"context"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestToAuditProtoPreservesFinalRecord(t *testing.T) {
	recordedAt := time.Date(2026, time.September, 8, 12, 0, 0, 0, time.UTC)
	record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: recordedAt, TraceID: "trace", SubmittedForm: req.CapturedForm{Body: []byte("submitted"), OriginalBodyBytes: 9}, ReturnedDisposition: req.ActionInject, AppliedOutcome: req.OutcomeAllowed, UpstreamInvocation: req.UpstreamCompleted, InjectedForms: []req.CapturedForm{{Body: []byte("first"), OriginalBodyBytes: 5, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}, {Body: []byte("second"), OriginalBodyBytes: 6, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}}}

	got := toAuditProto(record)
	if got.GetAuditRecordId() != record.ID || !got.GetRecordedAt().AsTime().Equal(recordedAt) || got.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_INJECT || got.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED {
		t.Fatalf("record = %#v", got)
	}
	if len(got.GetInjectedForms()) != 2 || string(got.GetInjectedForms()[1].GetBody()) != "second" || got.GetInjectedForms()[0].GetFabricOriginId() != "cf" {
		t.Fatalf("injected forms = %#v", got.GetInjectedForms())
	}
}

type duplicateAuditClient struct{}

func (duplicateAuditClient) AppendAuditRecord(context.Context, *api.AppendAuditRecordRequest, ...grpc.CallOption) (*api.AppendAuditRecordResponse, error) {
	return nil, status.Error(codes.AlreadyExists, "duplicate")
}
func (duplicateAuditClient) ListAuditRecords(context.Context, *api.ListAuditRecordsRequest, ...grpc.CallOption) (*api.AuditRecordPage, error) {
	return nil, nil
}
func (duplicateAuditClient) GetAuditRecord(context.Context, *api.GetAuditRecordRequest, ...grpc.CallOption) (*api.AuditRecord, error) {
	return nil, nil
}
func (duplicateAuditClient) ListAuditFilters(context.Context, *api.ListAuditFiltersRequest, ...grpc.CallOption) (*api.AuditFilters, error) {
	return nil, nil
}

func TestAuditJournalTreatsDuplicateAsDelivered(t *testing.T) {
	journal := auditJournal{client: duplicateAuditClient{}}
	if err := journal.Create(context.Background(), req.Record{}); err != nil {
		t.Fatalf("Create = %v, want duplicate delivery confirmation", err)
	}
}
