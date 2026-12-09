// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditcodec

import (
	"errors"
	"strings"
	"time"
	"unicode"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"github.com/ioc-project/cognition-fabric/api/destination"
	api "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func validObservationID(value string) bool {
	return value != "" && len(value) <= 256 && !strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func validActivity(traceID, spanID string) bool {
	tid, te := trace.TraceIDFromHex(traceID)
	sid, se := trace.SpanIDFromHex(spanID)
	return te == nil && se == nil && tid.IsValid() && sid.IsValid() && tid.String() == traceID && sid.String() == spanID
}

func fromMiddlewareContext(c *req.MiddlewareContext, localRejection bool) (req.MiddlewareContext, error) {
	if c == nil {
		return req.MiddlewareContext{}, errors.New("middleware context is required")
	}
	for _, value := range []string{c.EvaluationID, c.RequestID, c.GatewayID, c.SandboxID} {
		if !validObservationID(value) && !(localRejection && value == "") {
			return req.MiddlewareContext{}, errors.New("middleware requires bounded evaluation/request/gateway/sandbox IDs")
		}
	}
	for _, value := range []string{c.Method, c.Scheme, c.Host, c.Path} {
		if len(value) > 8192 || strings.ContainsFunc(value, unicode.IsControl) || (!localRejection && strings.TrimSpace(value) == "") {
			return req.MiddlewareContext{}, errors.New("middleware requires a bounded HTTP target")
		}
	}
	if !localRejection && ((c.Scheme != "http" && c.Scheme != "https") || c.Port == 0 || c.Port > 65535) {
		return req.MiddlewareContext{}, errors.New("middleware requires an HTTP scheme and valid port")
	}
	return req.MiddlewareContext{EvaluationID: c.EvaluationID, RequestID: c.RequestID, GatewayID: c.GatewayID, SandboxID: c.SandboxID, Method: c.Method, Scheme: c.Scheme, Host: c.Host, Path: c.Path, Port: c.Port}, nil
}

func fromMiddlewareObservation(r req.Record) (req.Record, error) {
	if r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified || r.ModifiedForm != nil || len(r.InjectedForms) != 0 {
		return req.Record{}, errors.New("middleware observations cannot assert application or mutation")
	}
	localRejection := r.MiddlewareAuthorization != nil && r.DegradationReason == "local_validation" && r.ReturnedDisposition == req.ActionUnspecified
	if strings.TrimSpace(r.MASID) == "" || strings.TrimSpace(r.SourceAgentID) == "" {
		return req.Record{}, errors.New("middleware observations require MAS and source workload identities")
	}
	generic := ""
	if r.DestinationID != nil {
		generic = *r.DestinationID
	}
	dest, err := destination.Resolve(generic, r.DestinationAgentID)
	if err != nil {
		return req.Record{}, err
	}
	if !localRejection && (!validActivity(r.TraceID, r.SpanID) || strings.TrimSpace(dest) == "") {
		return req.Record{}, errors.New("middleware observations require activity and workload identities outside local validation rejection")
	}
	submitted, err := validateForm(r.SubmittedForm)
	if err != nil || hasFabricProvenance(submitted) {
		return req.Record{}, errors.New("invalid middleware submitted_form")
	}
	out := req.Record{
		ID:                  r.ID,
		RecordedAt:          r.RecordedAt,
		TraceID:             r.TraceID,
		SpanID:              r.SpanID,
		MediationItemID:     r.MediationItemID,
		EpisodeURN:          r.EpisodeURN,
		MASID:               r.MASID,
		SourceAgentID:       r.SourceAgentID,
		DestinationAgentID:  r.DestinationAgentID,
		DestinationID:       r.DestinationID,
		Direction:           r.Direction,
		Protocol:            r.Protocol,
		Route:               r.Route,
		ItemKind:            r.ItemKind,
		OperatingModel:      r.OperatingModel,
		Extra:               r.Extra,
		BoundaryEvidence:    r.BoundaryEvidence,
		SubmittedForm:       submitted,
		ReturnedDisposition: r.ReturnedDisposition,
		AppliedOutcome:      req.OutcomeUnspecified,
		UpstreamInvocation:  req.UpstreamUnspecified,
		DispositionReason:   r.DispositionReason,
		DecidingCFIdentity:  r.DecidingCFIdentity,
		DegradationReason:   r.DegradationReason,
	}
	if a := r.MiddlewareAuthorization; a != nil {
		context, err := fromMiddlewareContext(&a.Context, localRejection)
		if err != nil {
			return req.Record{}, err
		}
		if a.LatencyMs < 0 || (out.ReturnedDisposition == req.ActionUnspecified && strings.TrimSpace(out.DegradationReason) == "") {
			return req.Record{}, errors.New("middleware authorization requires nonnegative latency and a disposition or failure classification")
		}
		out.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: context, LatencyMs: a.LatencyMs}
		return out, nil
	}
	o := r.MiddlewareResponseObservation
	if o == nil {
		return req.Record{}, errors.New("middleware response observation is required")
	}
	if out.ReturnedDisposition != req.ActionUnspecified || out.DegradationReason != "" || out.DispositionReason != "" || out.DecidingCFIdentity != "" || len(submitted.Body) != 0 || submitted.OriginalBodyBytes != 0 || submitted.Truncated || submitted.Redacted {
		return req.Record{}, errors.New("middleware response cannot assert a decision or top-level capture")
	}
	context, err := fromMiddlewareContext(&o.Context, false)
	if err != nil {
		return req.Record{}, err
	}
	id, err := uuid.Parse(o.AuthorizationRecordID)
	if err != nil || id.String() != o.AuthorizationRecordID || id.String() == out.ID {
		return req.Record{}, errors.New("middleware response requires a distinct authorization record UUID")
	}
	if !validTime(o.StartedAt) || !validTime(o.CompletedAt) || o.CompletedAt.Before(o.StartedAt) || o.LatencyMs < 0 {
		return req.Record{}, errors.New("middleware response requires ordered timestamps and nonnegative latency")
	}
	if !validObservationID(o.Terminal) || (o.StatusCode != 0 && (o.StatusCode < 100 || o.StatusCode > 599)) {
		return req.Record{}, errors.New("middleware response requires a bounded terminal classification and valid HTTP status")
	}
	if o.StreamComplete && (!o.BodyObserved || o.Terminal != "MIDDLEWARE_SESSION_END_REASON_NORMAL") {
		return req.Record{}, errors.New("complete middleware response requires an observed body stream and normal terminal reason")
	}
	observation := &req.MiddlewareResponseObservation{Context: context, AuthorizationRecordID: id.String(), StartedAt: o.StartedAt, CompletedAt: o.CompletedAt, LatencyMs: o.LatencyMs, StatusCode: o.StatusCode, Terminal: o.Terminal, BodyObserved: o.BodyObserved, StreamComplete: o.StreamComplete}
	if o.ResponseForm != nil {
		form, err := validateForm(*o.ResponseForm)
		if err != nil || hasFabricProvenance(form) || !observation.BodyObserved {
			return req.Record{}, errors.New("middleware response capture requires an observed body without fabric provenance")
		}
		observation.ResponseForm = &form
	}
	out.MiddlewareResponseObservation = observation
	return out, nil
}

func validTime(t time.Time) bool { return timestamppb.New(t).CheckValid() == nil }
func validateForm(f req.CapturedForm) (req.CapturedForm, error) {
	if f.OriginalBodyBytes < 0 {
		return req.CapturedForm{}, errors.New("original_body_bytes must not be negative")
	}
	return f, nil
}

// Validate checks domain records before conversion can collapse observation variants.
func Validate(r req.Record) (req.Record, error) {
	variants := 0
	for _, present := range []bool{r.MiddlewareAuthorization != nil, r.MiddlewareResponseObservation != nil} {
		if present {
			variants++
		}
	}
	if variants > 1 {
		return req.Record{}, errors.New("audit record must contain only one observation variant")
	}

	if r.MiddlewareAuthorization == nil && r.MiddlewareResponseObservation == nil {
		return FromProto(ToProto(r))
	}
	id, err := uuid.Parse(r.ID)
	if err != nil || id.String() != r.ID {
		return req.Record{}, errors.New("audit_record_id must be a UUID")
	}
	if !validTime(r.RecordedAt) {
		return req.Record{}, errors.New("recorded_at must be a valid timestamp")
	}
	if !knownDomainAction(r.ReturnedDisposition) {
		return req.Record{}, errors.New("record contains an unknown enum value")
	}
	return fromMiddlewareObservation(r)
}
func knownDomainAction(a req.Action) bool {
	switch a {
	case req.ActionUnspecified, req.ActionAllow, req.ActionBlock, req.ActionModify, req.ActionInject:
		return true
	}
	return false
}

func middlewareContextToProto(c req.MiddlewareContext) *api.MiddlewareContext {
	return &api.MiddlewareContext{EvaluationId: c.EvaluationID, RequestId: c.RequestID, GatewayId: c.GatewayID, SandboxId: c.SandboxID, Method: c.Method, Scheme: c.Scheme, Host: c.Host, Path: c.Path, Port: c.Port}
}
func middlewareContextFromProto(c *api.MiddlewareContext) req.MiddlewareContext {
	return req.MiddlewareContext{EvaluationID: c.GetEvaluationId(), RequestID: c.GetRequestId(), GatewayID: c.GetGatewayId(), SandboxID: c.GetSandboxId(), Method: c.GetMethod(), Scheme: c.GetScheme(), Host: c.GetHost(), Path: c.GetPath(), Port: c.GetPort()}
}
func middlewareToProto(r req.Record, out *api.AuditRecord) {
	if a := r.MiddlewareAuthorization; a != nil {
		out.Observation = &api.AuditRecord_MiddlewareAuthorization{MiddlewareAuthorization: &api.MiddlewareAuthorization{Context: middlewareContextToProto(a.Context), LatencyMs: a.LatencyMs}}
	}
	if o := r.MiddlewareResponseObservation; o != nil {
		response := &api.MiddlewareResponseObservation{Context: middlewareContextToProto(o.Context), AuthorizationRecordId: o.AuthorizationRecordID, StartedAt: timestamppb.New(o.StartedAt), CompletedAt: timestamppb.New(o.CompletedAt), LatencyMs: o.LatencyMs, StatusCode: o.StatusCode, Terminal: o.Terminal, BodyObserved: o.BodyObserved, StreamComplete: o.StreamComplete}
		if o.ResponseForm != nil {
			response.ResponseForm = toProtoForm(*o.ResponseForm)
		}
		out.Observation = &api.AuditRecord_MiddlewareResponseObservation{MiddlewareResponseObservation: response}
	}
}
func middlewareFromProto(r *api.AuditRecord) (req.Record, error) {
	var submitted req.CapturedForm
	if r.GetSubmittedForm() != nil {
		var err error
		submitted, err = fromProtoForm(r.GetSubmittedForm())
		if err != nil {
			return req.Record{}, err
		}
	}
	out := req.Record{
		ID:                  r.GetAuditRecordId(),
		RecordedAt:          r.GetRecordedAt().AsTime(),
		TraceID:             r.GetTraceId(),
		SpanID:              r.GetSpanId(),
		MediationItemID:     r.GetMediationItemId(),
		EpisodeURN:          r.GetEpisodeUrn(),
		MASID:               r.GetMasId(),
		SourceAgentID:       r.GetSourceAgentId(),
		DestinationAgentID:  r.GetDestinationAgentId(),
		DestinationID:       r.DestinationId,
		Direction:           (*req.Direction)(r.Direction),
		Protocol:            r.GetProtocol(),
		Route:               r.GetRoute(),
		ItemKind:            r.GetItemKind(),
		OperatingModel:      r.GetOperatingModel(),
		Extra:               r.GetExtra(),
		BoundaryEvidence:    r.GetBoundaryEvidence(),
		SubmittedForm:       submitted,
		ReturnedDisposition: FromAction(r.GetReturnedDisposition()),
		AppliedOutcome:      FromOutcome(r.GetAppliedOutcome()),
		UpstreamInvocation:  fromUpstream(r.GetUpstreamInvocation()),
		DispositionReason:   r.GetDispositionReason(),
		DecidingCFIdentity:  r.GetDecidingCfIdentity(),
		DegradationReason:   r.GetDegradationReason(),
	}
	if r.GetModifiedForm() != nil || len(r.GetInjectedForms()) != 0 {
		return req.Record{}, errors.New("middleware observations cannot assert mutation")
	}
	if a := r.GetMiddlewareAuthorization(); a != nil {
		if a.GetContext() == nil {
			return req.Record{}, errors.New("middleware context is required")
		}
		out.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: middlewareContextFromProto(a.GetContext()), LatencyMs: a.GetLatencyMs()}
	}
	if o := r.GetMiddlewareResponseObservation(); o != nil {
		if o.GetContext() == nil || o.GetStartedAt() == nil || o.GetStartedAt().CheckValid() != nil || o.GetCompletedAt() == nil || o.GetCompletedAt().CheckValid() != nil {
			return req.Record{}, errors.New("middleware response requires context and valid timestamps")
		}
		response := &req.MiddlewareResponseObservation{Context: middlewareContextFromProto(o.GetContext()), AuthorizationRecordID: o.GetAuthorizationRecordId(), StartedAt: o.GetStartedAt().AsTime(), CompletedAt: o.GetCompletedAt().AsTime(), LatencyMs: o.GetLatencyMs(), StatusCode: o.GetStatusCode(), Terminal: o.GetTerminal(), BodyObserved: o.GetBodyObserved(), StreamComplete: o.GetStreamComplete()}
		if o.GetResponseForm() != nil {
			form, err := fromProtoForm(o.GetResponseForm())
			if err != nil {
				return req.Record{}, err
			}
			response.ResponseForm = &form
		}
		out.MiddlewareResponseObservation = response
	}
	return fromMiddlewareObservation(out)
}
