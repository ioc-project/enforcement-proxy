// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditcodec

import (
	"errors"
	"strings"
	"unicode"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
)

func middlewareContextToProto(c req.MiddlewareContext) *api.MiddlewareContext {
	return &api.MiddlewareContext{EvaluationId: c.EvaluationID, RequestId: c.RequestID, GatewayId: c.GatewayID, SandboxId: c.SandboxID, Method: c.Method, Scheme: c.Scheme, Host: c.Host, Path: c.Path, Port: c.Port}
}

func fromMiddlewareContext(c *api.MiddlewareContext, localRejection bool) (req.MiddlewareContext, error) {
	if c == nil {
		return req.MiddlewareContext{}, errors.New("middleware context is required")
	}
	for _, value := range []string{c.GetEvaluationId(), c.GetRequestId(), c.GetGatewayId(), c.GetSandboxId()} {
		if !validObservationID(value) && !(localRejection && value == "") {
			return req.MiddlewareContext{}, errors.New("middleware requires bounded evaluation/request/gateway/sandbox IDs")
		}
	}
	for _, value := range []string{c.GetMethod(), c.GetScheme(), c.GetHost(), c.GetPath()} {
		if len(value) > 8192 || strings.ContainsFunc(value, unicode.IsControl) || (!localRejection && strings.TrimSpace(value) == "") {
			return req.MiddlewareContext{}, errors.New("middleware requires a bounded HTTP target")
		}
	}
	if !localRejection && ((c.GetScheme() != "http" && c.GetScheme() != "https") || c.GetPort() == 0 || c.GetPort() > 65535) {
		return req.MiddlewareContext{}, errors.New("middleware requires an HTTP scheme and valid port")
	}
	return req.MiddlewareContext{EvaluationID: c.GetEvaluationId(), RequestID: c.GetRequestId(), GatewayID: c.GetGatewayId(), SandboxID: c.GetSandboxId(), Method: c.GetMethod(), Scheme: c.GetScheme(), Host: c.GetHost(), Path: c.GetPath(), Port: c.GetPort()}, nil
}

func fromMiddlewareObservation(r *api.AuditRecord) (req.Record, error) {
	if r.GetAppliedOutcome() != api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED || r.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED || r.GetModifiedForm() != nil || len(r.GetInjectedForms()) != 0 {
		return req.Record{}, errors.New("middleware observations cannot assert application or mutation")
	}
	localRejection := r.GetMiddlewareAuthorization() != nil && r.GetDegradationReason() == "local_validation" && r.GetReturnedDisposition() == api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED
	if strings.TrimSpace(r.GetMasId()) == "" || strings.TrimSpace(r.GetSourceAgentId()) == "" {
		return req.Record{}, errors.New("middleware observations require MAS and source workload identities")
	}
	if !localRejection && (!validActivity(r.GetTraceId(), r.GetSpanId()) || strings.TrimSpace(r.GetDestinationAgentId()) == "") {
		return req.Record{}, errors.New("middleware observations require activity and workload identities outside local validation rejection")
	}
	var submitted req.CapturedForm
	if r.GetSubmittedForm() != nil {
		var err error
		submitted, err = fromProtoForm(r.GetSubmittedForm())
		if err != nil || hasFabricProvenance(submitted) {
			return req.Record{}, errors.New("invalid middleware submitted_form")
		}
	}
	out := req.Record{ID: r.GetAuditRecordId(), RecordedAt: r.GetRecordedAt().AsTime(), TraceID: r.GetTraceId(), SpanID: r.GetSpanId(), MediationItemID: r.GetMediationItemId(), EpisodeURN: r.GetEpisodeUrn(), MASID: r.GetMasId(), SourceAgentID: r.GetSourceAgentId(), DestinationAgentID: r.GetDestinationAgentId(), Protocol: r.GetProtocol(), Route: r.GetRoute(), ItemKind: r.GetItemKind(), OperatingModel: r.GetOperatingModel(), Extra: r.GetExtra(), BoundaryEvidence: r.GetBoundaryEvidence(), SubmittedForm: submitted, ReturnedDisposition: FromAction(r.GetReturnedDisposition()), AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, DispositionReason: r.GetDispositionReason(), DecidingCFIdentity: r.GetDecidingCfIdentity(), DegradationReason: r.GetDegradationReason()}
	if a := r.GetMiddlewareAuthorization(); a != nil {
		context, err := fromMiddlewareContext(a.GetContext(), localRejection)
		if err != nil {
			return req.Record{}, err
		}
		if a.GetLatencyMs() < 0 || (out.ReturnedDisposition == req.ActionUnspecified && strings.TrimSpace(out.DegradationReason) == "") {
			return req.Record{}, errors.New("middleware authorization requires nonnegative latency and a disposition or failure classification")
		}
		out.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: context, LatencyMs: a.GetLatencyMs()}
		return out, nil
	}
	o := r.GetMiddlewareResponseObservation()
	if o == nil {
		return req.Record{}, errors.New("middleware response observation is required")
	}
	if out.ReturnedDisposition != req.ActionUnspecified || out.DegradationReason != "" || out.DispositionReason != "" || out.DecidingCFIdentity != "" || len(submitted.Body) != 0 || submitted.OriginalBodyBytes != 0 || submitted.Truncated || submitted.Redacted {
		return req.Record{}, errors.New("middleware response cannot assert a decision or top-level capture")
	}
	context, err := fromMiddlewareContext(o.GetContext(), false)
	if err != nil {
		return req.Record{}, err
	}
	id, err := uuid.Parse(o.GetAuthorizationRecordId())
	if err != nil || id.String() != o.GetAuthorizationRecordId() || id.String() == out.ID {
		return req.Record{}, errors.New("middleware response requires a distinct authorization record UUID")
	}
	if o.GetStartedAt() == nil || o.GetStartedAt().CheckValid() != nil || o.GetCompletedAt() == nil || o.GetCompletedAt().CheckValid() != nil || o.GetCompletedAt().AsTime().Before(o.GetStartedAt().AsTime()) || o.GetLatencyMs() < 0 {
		return req.Record{}, errors.New("middleware response requires ordered timestamps and nonnegative latency")
	}
	if !validObservationID(o.GetTerminal()) || (o.GetStatusCode() != 0 && (o.GetStatusCode() < 100 || o.GetStatusCode() > 599)) {
		return req.Record{}, errors.New("middleware response requires a bounded terminal classification and valid HTTP status")
	}
	if o.GetStreamComplete() && (!o.GetBodyObserved() || o.GetTerminal() != "MIDDLEWARE_SESSION_END_REASON_NORMAL") {
		return req.Record{}, errors.New("complete middleware response requires an observed body stream and normal terminal reason")
	}
	observation := &req.MiddlewareResponseObservation{Context: context, AuthorizationRecordID: id.String(), StartedAt: o.GetStartedAt().AsTime(), CompletedAt: o.GetCompletedAt().AsTime(), LatencyMs: o.GetLatencyMs(), StatusCode: o.GetStatusCode(), Terminal: o.GetTerminal(), BodyObserved: o.GetBodyObserved(), StreamComplete: o.GetStreamComplete()}
	if o.GetResponseForm() != nil {
		form, err := fromProtoForm(o.GetResponseForm())
		if err != nil || hasFabricProvenance(form) || !observation.BodyObserved {
			return req.Record{}, errors.New("middleware response capture requires an observed body without fabric provenance")
		}
		observation.ResponseForm = &form
	}
	out.MiddlewareResponseObservation = observation
	return out, nil
}
