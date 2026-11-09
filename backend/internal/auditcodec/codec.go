// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package auditcodec maps and validates audit records at the protobuf boundary.
package auditcodec

import (
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func FromProto(r *api.AuditRecord) (req.Record, error) {
	if r == nil {
		return req.Record{}, errors.New("record is required")
	}
	parsedID, err := uuid.Parse(r.GetAuditRecordId())
	if err != nil || parsedID.String() != r.GetAuditRecordId() {
		return req.Record{}, errors.New("audit_record_id must be a UUID")
	}
	if r.GetRecordedAt() == nil || r.GetRecordedAt().CheckValid() != nil {
		return req.Record{}, errors.New("recorded_at must be a valid timestamp")
	}
	if r.GetMiddlewareAuthorization() != nil || r.GetMiddlewareResponseObservation() != nil {
		if !knownAction(r.GetReturnedDisposition()) || !knownOutcome(r.GetAppliedOutcome()) || !knownUpstreamState(r.GetUpstreamInvocation()) {
			return req.Record{}, errors.New("record contains an unknown enum value")
		}
		return fromMiddlewareObservation(r)
	}
	if strings.TrimSpace(r.GetTraceId()) == "" {
		// A request rejected before CF can lack any native context. Keep its
		// audit UUID without manufacturing a trace that has no OTel span.
		unreferencedRejection := r.GetTraceId() == "" && r.GetSpanId() == "" && r.GetObservation() == nil &&
			r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED &&
			r.GetAppliedOutcome() == api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED &&
			r.GetUpstreamInvocation() == api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED &&
			r.GetDegradationReason() == "local_validation"
		if !unreferencedRejection {
			return req.Record{}, errors.New("trace_id is required outside unreferenced local rejection")
		}
	}
	if !knownAction(r.GetReturnedDisposition()) || !knownOutcome(r.GetAppliedOutcome()) || !knownUpstreamState(r.GetUpstreamInvocation()) {
		return req.Record{}, errors.New("record contains an unknown enum value")
	}
	if r.GetObservation() != nil {
		return fromObservation(r)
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
	// A returned CF verdict and the adapter's final application are separate
	// evidence. A local veto or teardown may prevent an allowed invocation.
	localStop := r.GetDegradationReason() == "local_validation" || r.GetDegradationReason() == "canceled_before_upstream"
	if localStop && (r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED || r.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED || (r.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_ALLOW && r.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED)) {
		return req.Record{}, errors.New("local rejection or cancellation requires degraded outcome, no upstream invocation and allow or unspecified disposition")
	}
	if r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_ALLOW && r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED && !localStop {
		return req.Record{}, errors.New("allow disposition requires allowed outcome or explicit local rejection or cancellation")
	}
	if r.GetAppliedOutcome() == api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED && r.GetUpstreamInvocation() == api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED {
		return req.Record{}, errors.New("allowed records must declare upstream_invocation as attempted or completed")
	}
	if r.GetAppliedOutcome() == api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED && r.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_BLOCK {
		return req.Record{}, errors.New("blocked outcome requires block disposition")
	}
	if r.GetAppliedOutcome() == api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED && r.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED {
		return req.Record{}, errors.New("unsupported records must declare upstream_invocation as not_called")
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
	return req.Record{ID: r.GetAuditRecordId(), RecordedAt: r.GetRecordedAt().AsTime(), TraceID: r.GetTraceId(), SpanID: r.GetSpanId(), MediationItemID: r.GetMediationItemId(), EpisodeURN: r.GetEpisodeUrn(), MASID: r.GetMasId(), SourceAgentID: r.GetSourceAgentId(), DestinationAgentID: r.GetDestinationAgentId(), Protocol: r.GetProtocol(), Route: r.GetRoute(), ItemKind: r.GetItemKind(), OperatingModel: r.GetOperatingModel(), Extra: r.GetExtra(), BoundaryEvidence: r.GetBoundaryEvidence(), SubmittedForm: submitted, ModifiedForm: modified, InjectedForms: injected, ReturnedDisposition: FromAction(r.GetReturnedDisposition()), AppliedOutcome: FromOutcome(r.GetAppliedOutcome()), DispositionReason: r.GetDispositionReason(), DecidingCFIdentity: r.GetDecidingCfIdentity(), DegradationReason: r.GetDegradationReason(), UpstreamInvocation: fromUpstream(r.GetUpstreamInvocation())}, nil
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
func FromAction(a api.DispositionAction) req.Action {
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
func FromOutcome(a api.AppliedOutcome) req.Outcome {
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
func ToProto(r req.Record) *api.AuditRecord {
	out := &api.AuditRecord{AuditRecordId: r.ID, RecordedAt: timestamppb.New(r.RecordedAt), TraceId: r.TraceID, SpanId: r.SpanID, MediationItemId: r.MediationItemID, EpisodeUrn: r.EpisodeURN, MasId: r.MASID, SourceAgentId: r.SourceAgentID, DestinationAgentId: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Route, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, Extra: r.Extra, SubmittedForm: toProtoForm(r.SubmittedForm), ReturnedDisposition: toAction(r.ReturnedDisposition), AppliedOutcome: toOutcome(r.AppliedOutcome), DispositionReason: r.DispositionReason, DecidingCfIdentity: r.DecidingCFIdentity, DegradationReason: r.DegradationReason, UpstreamInvocation: toUpstream(r.UpstreamInvocation)}
	out.BoundaryEvidence = r.BoundaryEvidence
	if r.Authorization != nil {
		out.Observation = &api.AuditRecord_Authorization{Authorization: authorizationToProto(*r.Authorization)}
	}
	if r.ResponseObservation != nil {
		observation := r.ResponseObservation
		response := &api.ResponseObservation{AuthorizationRecordId: observation.AuthorizationRecordID, Authorization: authorizationToProto(observation.Authorization), StartedAt: timestamppb.New(observation.StartedAt), CompletedAt: timestamppb.New(observation.CompletedAt), ErrorCode: observation.ErrorCode, LatencyMs: observation.LatencyMs}
		if observation.ResponseForm != nil {
			response.ResponseForm = toProtoForm(*observation.ResponseForm)
		}
		out.Observation = &api.AuditRecord_ResponseObservation{ResponseObservation: response}
	}
	if r.MiddlewareAuthorization != nil {
		out.Observation = &api.AuditRecord_MiddlewareAuthorization{MiddlewareAuthorization: &api.MiddlewareAuthorization{Context: middlewareContextToProto(r.MiddlewareAuthorization.Context), LatencyMs: r.MiddlewareAuthorization.LatencyMs}}
	}
	if r.MiddlewareResponseObservation != nil {
		o := r.MiddlewareResponseObservation
		response := &api.MiddlewareResponseObservation{Context: middlewareContextToProto(o.Context), AuthorizationRecordId: o.AuthorizationRecordID, StartedAt: timestamppb.New(o.StartedAt), CompletedAt: timestamppb.New(o.CompletedAt), LatencyMs: o.LatencyMs, StatusCode: o.StatusCode, Terminal: o.Terminal, BodyObserved: o.BodyObserved, StreamComplete: o.StreamComplete}
		if o.ResponseForm != nil {
			response.ResponseForm = toProtoForm(*o.ResponseForm)
		}
		out.Observation = &api.AuditRecord_MiddlewareResponseObservation{MiddlewareResponseObservation: response}
	}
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
