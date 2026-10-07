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
	if r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED || r.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED || r.GetModifiedForm() != nil || len(r.GetInjectedForms()) != 0 {
		return req.Record{}, errors.New("endpoint observations cannot assert applied outcomes, upstream invocation or mutation")
	}
	if !validActivity(r.GetTraceId(), r.GetSpanId()) || strings.TrimSpace(r.GetMasId()) == "" || strings.TrimSpace(r.GetSourceAgentId()) == "" || strings.TrimSpace(r.GetDestinationAgentId()) == "" {
		return req.Record{}, errors.New("endpoint observations require activity and workload identities")
	}
	submitted, err := fromProtoForm(r.GetSubmittedForm())
	if err != nil || hasFabricProvenance(submitted) || len(submitted.Body) != 0 || submitted.OriginalBodyBytes != 0 {
		return req.Record{}, errors.New("endpoint observation submitted_form must be metadata only")
	}
	out := req.Record{ID: r.GetAuditRecordId(), RecordedAt: r.GetRecordedAt().AsTime(), TraceID: r.GetTraceId(), SpanID: r.GetSpanId(), MASID: r.GetMasId(), SourceAgentID: r.GetSourceAgentId(), DestinationAgentID: r.GetDestinationAgentId(), Protocol: r.GetProtocol(), Route: r.GetRoute(), ItemKind: r.GetItemKind(), OperatingModel: r.GetOperatingModel(), Extra: r.GetExtra(), SubmittedForm: submitted, ReturnedDisposition: FromAction(r.GetReturnedDisposition()), AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, DegradationReason: r.GetDegradationReason()}
	if a := r.GetAuthorization(); a != nil {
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
	if response == nil || r.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED || r.GetDegradationReason() != "" {
		return req.Record{}, errors.New("response observations cannot declare a new CF decision")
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
	case "", "transport_error", "timeout", "canceled", "remote_error":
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
	out.ResponseObservation = observation
	return out, nil
}
