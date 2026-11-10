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
	"google.golang.org/protobuf/types/known/timestamppb"
)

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
	if !localRejection && (!validActivity(r.TraceID, r.SpanID) || strings.TrimSpace(r.DestinationAgentID) == "") {
		return req.Record{}, errors.New("middleware observations require activity and workload identities outside local validation rejection")
	}
	submitted, err := validateForm(r.SubmittedForm)
	if err != nil || hasFabricProvenance(submitted) {
		return req.Record{}, errors.New("invalid middleware submitted_form")
	}
	out := req.Record{ID: r.ID, RecordedAt: r.RecordedAt, TraceID: r.TraceID, SpanID: r.SpanID, MediationItemID: r.MediationItemID, EpisodeURN: r.EpisodeURN, MASID: r.MASID, SourceAgentID: r.SourceAgentID, DestinationAgentID: r.DestinationAgentID, Protocol: r.Protocol, Route: r.Route, ItemKind: r.ItemKind, OperatingModel: r.OperatingModel, Extra: r.Extra, BoundaryEvidence: r.BoundaryEvidence, SubmittedForm: submitted, ReturnedDisposition: r.ReturnedDisposition, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, DispositionReason: r.DispositionReason, DecidingCFIdentity: r.DecidingCFIdentity, DegradationReason: r.DegradationReason}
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

// Validate retains transport-neutral validation even for observations absent from the pinned CFN contract.
func Validate(r req.Record) (req.Record, error) {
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
