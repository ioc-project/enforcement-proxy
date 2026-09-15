package grpc

import (
	"context"
	"errors"
	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	"strconv"
	"strings"
)

type AuditServer struct {
	api.UnimplementedAuditServiceServer
	svc    bff.AuditService
	writer req.Writer
}

func NewAuditServer(s bff.AuditService, writer req.Writer) *AuditServer {
	return &AuditServer{svc: s, writer: writer}
}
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

func (s *AuditServer) AppendAuditRecord(ctx context.Context, in *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
	if s.writer == nil {
		return nil, status.Error(codes.FailedPrecondition, "audit writer is not configured")
	}
	record, err := fromAppendRequest(in)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if err := s.writer.Create(ctx, record); err != nil {
		if errors.Is(err, req.ErrAlreadyExists) {
			return nil, status.Error(codes.AlreadyExists, err.Error())
		}
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &api.AppendAuditRecordResponse{AuditRecordId: record.ID}, nil
}

func fromAppendRequest(in *api.AppendAuditRecordRequest) (req.Record, error) {
	if in == nil || in.GetRecord() == nil {
		return req.Record{}, errors.New("record is required")
	}
	r := in.GetRecord()
	parsedID, err := uuid.Parse(r.GetAuditRecordId())
	if err != nil || parsedID.String() != r.GetAuditRecordId() {
		return req.Record{}, errors.New("audit_record_id must be a UUID")
	}
	if r.GetRecordedAt() == nil || r.GetRecordedAt().CheckValid() != nil {
		return req.Record{}, errors.New("recorded_at must be a valid timestamp")
	}
	if strings.TrimSpace(r.GetTraceId()) == "" {
		return req.Record{}, errors.New("trace_id is required")
	}
	if !knownAction(r.GetReturnedDisposition()) || !knownOutcome(r.GetAppliedOutcome()) || !knownUpstreamState(r.GetUpstreamInvocation()) {
		return req.Record{}, errors.New("record contains an unknown enum value")
	}
	if r.GetUpstreamInvocation() == api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED {
		return req.Record{}, errors.New("upstream_invocation is required")
	}
	if r.GetAppliedOutcome() == api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED {
		return req.Record{}, errors.New("applied_outcome is required")
	}
	if r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED && r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED && r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED {
		return req.Record{}, errors.New("returned_disposition may be unspecified only for degraded or unsupported records")
	}
	submitted, err := fromProtoForm(r.GetSubmittedForm())
	if err != nil {
		return req.Record{}, fmtFormError("submitted_form", err)
	}
	if hasFabricProvenance(submitted) {
		return req.Record{}, errors.New("submitted_form must not declare fabric provenance")
	}
	var modified *req.CapturedForm
	if r.GetModifiedForm() != nil {
		form, err := fromProtoForm(r.GetModifiedForm())
		if err != nil {
			return req.Record{}, fmtFormError("modified_form", err)
		}
		if hasFabricProvenance(form) {
			return req.Record{}, errors.New("modified_form must not declare fabric provenance")
		}
		modified = &form
	}
	injected := make([]req.CapturedForm, 0, len(r.GetInjectedForms()))
	for index, form := range r.GetInjectedForms() {
		converted, err := fromProtoForm(form)
		if err != nil {
			return req.Record{}, fmtFormError("injected_forms["+strconv.Itoa(index)+"]", err)
		}
		injected = append(injected, converted)
		if strings.TrimSpace(converted.FabricOriginID) == "" || strings.TrimSpace(converted.FabricOriginAttestation) == "" {
			return req.Record{}, errors.New("injected_forms[" + strconv.Itoa(index) + "] require fabric origin and attestation")
		}
	}
	if r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_ALLOW && r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED {
		return req.Record{}, errors.New("allow disposition requires allowed outcome")
	}
	if r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_ALLOW && r.GetUpstreamInvocation() == api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED {
		return req.Record{}, errors.New("allow records must declare upstream_invocation as attempted or completed")
	}
	if r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_BLOCK && r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED {
		return req.Record{}, errors.New("block disposition requires blocked outcome")
	}
	if r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_MODIFY && r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED && modified == nil {
		return req.Record{}, errors.New("modify records require modified_form")
	}
	if r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_INJECT && r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED && len(injected) == 0 {
		return req.Record{}, errors.New("inject records require injected_forms")
	}
	if r.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_MODIFY && modified != nil {
		return req.Record{}, errors.New("modified_form requires modify disposition")
	}
	if r.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_INJECT && len(injected) != 0 {
		return req.Record{}, errors.New("injected_forms require inject disposition")
	}
	if r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_BLOCK {
		if r.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED {
			return req.Record{}, errors.New("block records must declare upstream_invocation as not_called")
		}
	}
	if (r.GetAppliedOutcome() == api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED || (r.GetAppliedOutcome() == api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED && r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED)) && strings.TrimSpace(r.GetDegradationReason()) == "" {
		return req.Record{}, errors.New("degraded and dispositionless unsupported records require degradation_reason")
	}
	return req.Record{ID: r.GetAuditRecordId(), RecordedAt: r.GetRecordedAt().AsTime(), TraceID: r.GetTraceId(), MediationItemID: r.GetMediationItemId(), EpisodeURN: r.GetEpisodeUrn(), MASID: r.GetMasId(), SourceAgentID: r.GetSourceAgentId(), DestinationAgentID: r.GetDestinationAgentId(), Protocol: r.GetProtocol(), Route: r.GetRoute(), ItemKind: r.GetItemKind(), OperatingModel: r.GetOperatingModel(), Extra: r.GetExtra(), SubmittedForm: submitted, ModifiedForm: modified, InjectedForms: injected, ReturnedDisposition: fromAction(r.GetReturnedDisposition()), AppliedOutcome: fromOutcome(r.GetAppliedOutcome()), DispositionReason: r.GetDispositionReason(), DecidingCFIdentity: r.GetDecidingCfIdentity(), DegradationReason: r.GetDegradationReason(), UpstreamInvocation: fromUpstream(r.GetUpstreamInvocation())}, nil
}

func fromProtoForm(form *api.CapturedForm) (req.CapturedForm, error) {
	if form == nil {
		return req.CapturedForm{}, errors.New("is required")
	}
	if form.GetOriginalBodyBytes() < 0 {
		return req.CapturedForm{}, errors.New("original_body_bytes must not be negative")
	}
	return req.CapturedForm{ContentType: form.GetContentType(), Body: form.GetBody(), Truncated: form.GetTruncated(), Redacted: form.GetRedacted(), OriginalBodyBytes: form.GetOriginalBodyBytes(), FabricOriginID: form.GetFabricOriginId(), FabricOriginAttestation: form.GetFabricOriginAttestation()}, nil
}

func fmtFormError(field string, err error) error { return errors.New(field + " " + err.Error()) }

func hasFabricProvenance(form req.CapturedForm) bool {
	return strings.TrimSpace(form.FabricOriginID) != "" || strings.TrimSpace(form.FabricOriginAttestation) != ""
}

func knownAction(a api.DispositionAction) bool {
	_, ok := api.DispositionAction_name[int32(a)]
	return ok
}

func knownOutcome(o api.AppliedOutcome) bool {
	_, ok := api.AppliedOutcome_name[int32(o)]
	return ok
}

func knownUpstreamState(s api.UpstreamInvocationState) bool {
	_, ok := api.UpstreamInvocationState_name[int32(s)]
	return ok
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
func fromUpstream(a api.UpstreamInvocationState) req.UpstreamState {
	switch a {
	case api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED:
		return req.UpstreamNotCalled
	case api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_ATTEMPTED:
		return req.UpstreamAttempted
	case api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED:
		return req.UpstreamCompleted
	default:
		// Unreachable: knownUpstreamState + UNSPECIFIED rejection guard above prevent any
		// unknown value from reaching here. Consistent sentinel avoids a bare empty string.
		return req.UpstreamState("unspecified")
	}
}
func toProto(r req.Record) *api.AuditRecord {
	out := &api.AuditRecord{AuditRecordId: r.ID, RecordedAt: timestamppb.New(r.RecordedAt), TraceId: r.TraceID, MediationItemId: r.MediationItemID, EpisodeUrn: r.EpisodeURN, MasId: r.MASID, SourceAgentId: r.SourceAgentID, DestinationAgentId: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Route, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, Extra: r.Extra, SubmittedForm: toProtoForm(r.SubmittedForm), ReturnedDisposition: toAction(r.ReturnedDisposition), AppliedOutcome: toOutcome(r.AppliedOutcome), DispositionReason: r.DispositionReason, DecidingCfIdentity: r.DecidingCFIdentity, DegradationReason: r.DegradationReason, UpstreamInvocation: toUpstream(r.UpstreamInvocation)}
	if r.ModifiedForm != nil {
		out.ModifiedForm = toProtoForm(*r.ModifiedForm)
	}
	for _, form := range r.InjectedForms {
		out.InjectedForms = append(out.InjectedForms, toProtoForm(form))
	}
	return out
}

func toProtoForm(form req.CapturedForm) *api.CapturedForm {
	return &api.CapturedForm{ContentType: form.ContentType, Body: form.Body, Truncated: form.Truncated, Redacted: form.Redacted, OriginalBodyBytes: form.OriginalBodyBytes, FabricOriginId: form.FabricOriginID, FabricOriginAttestation: form.FabricOriginAttestation}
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
