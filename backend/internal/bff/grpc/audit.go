package grpc

import (
	"context"
	"errors"
	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	"strconv"
)

type AuditServer struct {
	api.UnimplementedAuditServiceServer
	svc bff.AuditService
}

func NewAuditServer(s bff.AuditService) *AuditServer { return &AuditServer{svc: s} }
func (s *AuditServer) ListAuditRecords(ctx context.Context, in *api.ListAuditRecordsRequest) (*api.AuditRecordPage, error) {
	offset := 0
	if token := in.GetPageToken(); token != "" {
		var err error
		offset, err = strconv.Atoi(token)
		if err != nil || offset < 0 {
			return nil, status.Error(codes.InvalidArgument, "page_token must be a non-negative offset")
		}
	}
	query := req.Query{TraceID: in.GetTraceId(), SourceAgentID: in.GetSourceAgentId(), DestinationAgentID: in.GetDestinationAgentId(), PageSize: int(in.GetPageSize()), Offset: offset}
	if in.GetDisposition() != api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED {
		query.Disposition = fromAction(in.GetDisposition())
	}
	if in.GetOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED {
		query.Outcome = fromOutcome(in.GetOutcome())
	}
	page, err := s.svc.List(ctx, query)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	out := &api.AuditRecordPage{TotalSize: page.Total}
	for _, r := range page.Records {
		out.Records = append(out.Records, toProto(r))
	}
	if page.NextOffset > 0 {
		out.NextPageToken = strconv.Itoa(page.NextOffset)
	}
	return out, nil
}
func (s *AuditServer) GetAuditRecord(ctx context.Context, in *api.GetAuditRecordRequest) (*api.AuditRecord, error) {
	r, err := s.svc.Get(ctx, in.GetAuditRecordId())
	if err != nil {
		if !errors.Is(err, req.ErrNotFound) {
			return nil, status.Error(codes.Internal, err.Error())
		}
		return nil, status.Error(codes.NotFound, err.Error())
	}
	return toProto(r), nil
}
func (s *AuditServer) ListAuditFilters(ctx context.Context, _ *api.ListAuditFiltersRequest) (*api.AuditFilters, error) {
	f, err := s.svc.Filters(ctx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	out := &api.AuditFilters{}
	for _, v := range f.SourceAgents {
		out.SourceAgents = append(out.SourceAgents, &api.AuditFilterOption{Value: v.Value, Count: v.Count})
	}
	for _, v := range f.DestinationAgents {
		out.DestinationAgents = append(out.DestinationAgents, &api.AuditFilterOption{Value: v.Value, Count: v.Count})
	}
	for _, v := range f.Dispositions {
		out.Dispositions = append(out.Dispositions, &api.AuditFilterOption{Value: v.Value, Count: v.Count})
	}
	for _, v := range f.Outcomes {
		out.Outcomes = append(out.Outcomes, &api.AuditFilterOption{Value: v.Value, Count: v.Count})
	}
	return out, nil
}
func fromAction(a api.DispositionAction) req.Action {
	switch a {
	case api.DispositionAction_DISPOSITION_ACTION_ALLOW:
		return req.ActionAllow
	case api.DispositionAction_DISPOSITION_ACTION_BLOCK:
		return req.ActionBlock
	case api.DispositionAction_DISPOSITION_ACTION_MODIFY:
		return req.ActionModify
	case api.DispositionAction_DISPOSITION_ACTION_INJECT:
		return req.ActionInject
	default:
		return req.ActionUnspecified
	}
}
func fromOutcome(a api.AppliedOutcome) req.Outcome {
	switch a {
	case api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED:
		return req.OutcomeAllowed
	case api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED:
		return req.OutcomeBlocked
	case api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED:
		return req.OutcomeDegraded
	case api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED:
		return req.OutcomeUnsupported
	default:
		return req.OutcomeUnspecified
	}
}
func toProto(r req.Record) *api.AuditRecord {
	return &api.AuditRecord{AuditRecordId: r.ID, RecordedAt: timestamppb.New(r.RecordedAt), TraceId: r.TraceID, MediationItemId: r.MediationItemID, EpisodeUrn: r.EpisodeURN, MasId: r.MASID, SourceAgentId: r.SourceAgentID, DestinationAgentId: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Route, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, SubmittedForm: &api.CapturedForm{ContentType: r.SubmittedForm.ContentType, Body: r.SubmittedForm.Body, Truncated: r.SubmittedForm.Truncated, Redacted: r.SubmittedForm.Redacted, OriginalBodyBytes: r.SubmittedForm.OriginalBodyBytes}, ReturnedDisposition: toAction(r.ReturnedDisposition), AppliedOutcome: toOutcome(r.AppliedOutcome), DispositionReason: r.DispositionReason, DecidingCfIdentity: r.DecidingCFIdentity, DegradationReason: r.DegradationReason, UpstreamInvocation: toUpstream(r.UpstreamInvocation)}
}

func toAction(a req.Action) api.DispositionAction {
	switch a {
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
func toOutcome(a req.Outcome) api.AppliedOutcome {
	switch a {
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
func toUpstream(a req.UpstreamState) api.UpstreamInvocationState {
	switch a {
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
