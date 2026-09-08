package sidecar

import (
	"context"
	"fmt"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// AuditJournal is the sidecar's proxy-owned path to the controller journal.
// It deliberately exposes only append semantics and never a database handle.
type AuditJournal interface {
	req.Writer
	Close() error
}

type auditJournal struct {
	client api.AuditServiceClient
	conn   *grpc.ClientConn
}

func DialAuditJournal(ctx context.Context, address string) (AuditJournal, error) {
	if address == "" {
		return nil, fmt.Errorf("sidecar audit journal: address is required")
	}
	dialCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// WithBlock makes startup fail fast on misconfiguration; a controller restart
	// during sidecar pod init causes a 2s delay + error rather than a silent miss.
	conn, err := grpc.DialContext(dialCtx, address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithBlock()) //nolint:staticcheck
	if err != nil {
		return nil, fmt.Errorf("sidecar audit journal: dial: %w", err)
	}
	return &auditJournal{client: api.NewAuditServiceClient(conn), conn: conn}, nil
}

func (j *auditJournal) Create(ctx context.Context, record req.Record) error {
	_, err := j.client.AppendAuditRecord(ctx, &api.AppendAuditRecordRequest{Record: toAuditProto(record)})
	if status.Code(err) == codes.AlreadyExists {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sidecar audit journal: append: %w", err)
	}
	return nil
}

func (j *auditJournal) Close() error { return j.conn.Close() }

func toAuditProto(record req.Record) *api.AuditRecord {
	out := &api.AuditRecord{AuditRecordId: record.ID, RecordedAt: timestamppb.New(record.RecordedAt), TraceId: record.TraceID, MediationItemId: record.MediationItemID, EpisodeUrn: record.EpisodeURN, MasId: record.MASID, SourceAgentId: record.SourceAgentID, DestinationAgentId: record.DestinationAgentID, Protocol: record.Protocol, Route: record.Route, ItemKind: record.ItemKind, OperatingModel: record.OperatingModel, SubmittedForm: toCapturedForm(record.SubmittedForm), ReturnedDisposition: toDispositionAction(record.ReturnedDisposition), AppliedOutcome: toAppliedOutcome(record.AppliedOutcome), DispositionReason: record.DispositionReason, DecidingCfIdentity: record.DecidingCFIdentity, DegradationReason: record.DegradationReason, UpstreamInvocation: toUpstreamState(record.UpstreamInvocation)}
	if record.ModifiedForm != nil {
		out.ModifiedForm = toCapturedForm(*record.ModifiedForm)
	}
	for _, form := range record.InjectedForms {
		out.InjectedForms = append(out.InjectedForms, toCapturedForm(form))
	}
	return out
}

func toCapturedForm(form req.CapturedForm) *api.CapturedForm {
	return &api.CapturedForm{ContentType: form.ContentType, Body: form.Body, Truncated: form.Truncated, Redacted: form.Redacted, OriginalBodyBytes: form.OriginalBodyBytes, FabricOriginId: form.FabricOriginID, FabricOriginAttestation: form.FabricOriginAttestation}
}

func toDispositionAction(action req.Action) api.DispositionAction {
	switch action {
	case req.ActionAllow:
		return api.DispositionAction_DISPOSITION_ACTION_ALLOW
	case req.ActionBlock:
		return api.DispositionAction_DISPOSITION_ACTION_BLOCK
	case req.ActionModify:
		return api.DispositionAction_DISPOSITION_ACTION_MODIFY
	case req.ActionInject:
		return api.DispositionAction_DISPOSITION_ACTION_INJECT
	default:
		return api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED
	}
}

func toAppliedOutcome(outcome req.Outcome) api.AppliedOutcome {
	switch outcome {
	case req.OutcomeAllowed:
		return api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED
	case req.OutcomeBlocked:
		return api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED
	case req.OutcomeDegraded:
		return api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED
	case req.OutcomeUnsupported:
		return api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED
	default:
		return api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED
	}
}

func toUpstreamState(state req.UpstreamState) api.UpstreamInvocationState {
	switch state {
	case req.UpstreamNotCalled:
		return api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED
	case req.UpstreamAttempted:
		return api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_ATTEMPTED
	case req.UpstreamCompleted:
		return api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED
	default:
		return api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED
	}
}
