// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditcodec

import (
	"errors"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func authorizationToProto(a req.AuthorizationContext) *api.AuthorizationContext {
	return &api.AuthorizationContext{EvaluationId: a.EvaluationID, MessageId: a.MessageID, SendTraceId: a.SendTraceID, SendSpanId: a.SendSpanID, LatencyMs: a.LatencyMs}
}

func fromAuthorization(a *api.AuthorizationContext) (*req.AuthorizationContext, error) {
	if a == nil || !validObservationID(a.GetEvaluationId()) || !validObservationID(a.GetMessageId()) || a.GetLatencyMs() < 0 {
		return nil, errors.New("authorization requires bounded evaluation/message IDs and nonnegative latency")
	}
	if !validActivity(a.GetSendTraceId(), a.GetSendSpanId()) {
		return nil, errors.New("authorization requires valid send trace/span IDs")
	}
	return &req.AuthorizationContext{EvaluationID: a.GetEvaluationId(), MessageID: a.GetMessageId(), SendTraceID: a.GetSendTraceId(), SendSpanID: a.GetSendSpanId(), LatencyMs: a.GetLatencyMs()}, nil
}

func validObservationID(value string) bool {
	return value != "" && len(value) <= 256 && !strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func validActivity(traceID, spanID string) bool {
	tid, te := trace.TraceIDFromHex(traceID)
	sid, se := trace.SpanIDFromHex(spanID)
	return te == nil && se == nil && tid.IsValid() && sid.IsValid() && tid.String() == traceID && sid.String() == spanID
}

func fromObservation(r *api.AuditRecord) (req.Record, error) {
	if r.GetModifiedForm() != nil || len(r.GetInjectedForms()) != 0 {
		return req.Record{}, errors.New("sender observations cannot assert mutation")
	}
	if !validActivity(r.GetTraceId(), r.GetSpanId()) || strings.TrimSpace(r.GetMasId()) == "" || strings.TrimSpace(r.GetSourceAgentId()) == "" || strings.TrimSpace(r.GetDestinationAgentId()) == "" {
		return req.Record{}, errors.New("endpoint observations require activity and workload identities")
	}
	submitted, err := fromProtoForm(r.GetSubmittedForm())
	if err != nil || hasFabricProvenance(submitted) || len(submitted.Body) != 0 || submitted.OriginalBodyBytes != 0 {
		return req.Record{}, errors.New("endpoint observation submitted_form must be metadata only")
	}
	out := req.Record{ID: r.GetAuditRecordId(), RecordedAt: r.GetRecordedAt().AsTime(), TraceID: r.GetTraceId(), SpanID: r.GetSpanId(), MASID: r.GetMasId(), SourceAgentID: r.GetSourceAgentId(), DestinationAgentID: r.GetDestinationAgentId(), Protocol: r.GetProtocol(), Route: r.GetRoute(), ItemKind: r.GetItemKind(), OperatingModel: r.GetOperatingModel(), Extra: r.GetExtra(), BoundaryEvidence: r.GetBoundaryEvidence(), MediationItemID: r.GetMediationItemId(), EpisodeURN: r.GetEpisodeUrn(), DispositionReason: r.GetDispositionReason(), DecidingCFIdentity: r.GetDecidingCfIdentity(), SubmittedForm: submitted, ReturnedDisposition: FromAction(r.GetReturnedDisposition()), AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, DegradationReason: r.GetDegradationReason()}
	if a := r.GetAuthorization(); a != nil {
		if r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED || r.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED {
			return req.Record{}, errors.New("authorization alone cannot assert application")
		}
		out.Authorization, err = fromAuthorization(a)
		if err != nil {
			return req.Record{}, err
		}
		if out.ReturnedDisposition == req.ActionUnspecified && out.DegradationReason == "" {
			return req.Record{}, errors.New("authorization without a CF disposition requires a failure classification")
		}
		return out, nil
	}
	response := r.GetResponseObservation()
	if response == nil {
		return req.Record{}, errors.New("sender response observation is required")
	}
	id, err := uuid.Parse(response.GetAuthorizationRecordId())
	if err != nil || id.String() != response.GetAuthorizationRecordId() || id.String() == out.ID {
		return req.Record{}, errors.New("response requires a distinct authorization record UUID")
	}
	auth, err := fromAuthorization(response.GetAuthorization())
	if err != nil {
		return req.Record{}, err
	}
	if response.GetStartedAt() == nil || response.GetStartedAt().CheckValid() != nil || response.GetCompletedAt() == nil || response.GetCompletedAt().CheckValid() != nil || response.GetCompletedAt().AsTime().Before(response.GetStartedAt().AsTime()) || response.GetLatencyMs() < 0 {
		return req.Record{}, errors.New("response requires valid ordered timestamps and nonnegative latency")
	}
	switch response.GetErrorCode() {
	case "", "transport_error", "timeout", "canceled", "remote_error", "blocked", "authorization_unavailable":
	default:
		return req.Record{}, errors.New("unknown response error classification")
	}
	observation := &req.ResponseObservation{AuthorizationRecordID: id.String(), Authorization: *auth, StartedAt: response.GetStartedAt().AsTime(), CompletedAt: response.GetCompletedAt().AsTime(), ErrorCode: response.GetErrorCode(), LatencyMs: response.GetLatencyMs()}
	if response.GetResponseForm() != nil {
		form, err := fromProtoForm(response.GetResponseForm())
		if err != nil || hasFabricProvenance(form) {
			return req.Record{}, errors.New("invalid response capture")
		}
		observation.ResponseForm = &form
	} else if response.GetErrorCode() == "" {
		return req.Record{}, errors.New("response requires a capture or error classification")
	}
	if r.GetAppliedOutcome() == api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED {
		// Older hosts emit reply evidence only. Preserve its unknown application state.
		if r.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED || out.ReturnedDisposition != req.ActionUnspecified || out.DegradationReason != "" || response.GetErrorCode() == "blocked" || response.GetErrorCode() == "authorization_unavailable" {
			return req.Record{}, errors.New("legacy response cannot assert an application or decision")
		}
	} else {
		out.AppliedOutcome = FromOutcome(r.GetAppliedOutcome())
		out.UpstreamInvocation = fromUpstream(r.GetUpstreamInvocation())
		if err := validateHostApplication(out, observation); err != nil {
			return req.Record{}, err
		}
	}
	out.ResponseObservation = observation
	return out, nil
}

// A host reports transport application, never successful remote business execution.
func validateHostApplication(r req.Record, o *req.ResponseObservation) error {
	switch r.AppliedOutcome {
	case req.OutcomeAllowed:
		if r.ReturnedDisposition == req.ActionAllow && r.DegradationReason == "" {
			if r.UpstreamInvocation == req.UpstreamCompleted && (o.ErrorCode == "" || o.ErrorCode == "remote_error") {
				return nil
			}
			if r.UpstreamInvocation == req.UpstreamAttempted && (o.ErrorCode == "transport_error" || o.ErrorCode == "timeout" || o.ErrorCode == "canceled") {
				return nil
			}
		}
	case req.OutcomeBlocked:
		if r.ReturnedDisposition == req.ActionBlock && r.UpstreamInvocation == req.UpstreamNotCalled && r.DegradationReason == "" && o.ErrorCode == "blocked" && o.ResponseForm == nil {
			return nil
		}
	case req.OutcomeUnsupported:
		if (r.ReturnedDisposition == req.ActionModify || r.ReturnedDisposition == req.ActionInject) && r.UpstreamInvocation == req.UpstreamNotCalled && r.DegradationReason != "" && o.ErrorCode == "authorization_unavailable" && o.ResponseForm == nil {
			return nil
		}
	case req.OutcomeDegraded:
		if (r.ReturnedDisposition == req.ActionUnspecified || r.ReturnedDisposition == req.ActionAllow || (r.ReturnedDisposition == req.ActionBlock && r.DegradationReason == "posture=fail_closed trigger=authorization_deadline")) && r.UpstreamInvocation == req.UpstreamNotCalled && r.DegradationReason != "" && o.ErrorCode == "authorization_unavailable" && o.ResponseForm == nil {
			return nil
		}
	}
	return errors.New("inconsistent sender application evidence")
}
