// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditcodec_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	api "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	cfaudit "github.com/ioc-project/cognition-fabric/cfn/pkg/audit"
)

func middlewareAuthorizationRecord() req.Record {
	r := req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", MASID: "mas", SourceAgentID: "a", DestinationAgentID: "b", MediationItemID: "item", EpisodeURN: "urn:episode:one", DispositionReason: "CF reason", DecidingCFIdentity: "CF", Extra: map[string]string{"ioc.transport": "http"}, ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified}
	r.Protocol, r.Route = "http", "/rpc"
	r.SubmittedForm = req.CapturedForm{ContentType: "application/json", Body: []byte(`{"token":"[REDACTED]"}`), OriginalBodyBytes: 30, Redacted: true}
	r.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "request-1", GatewayID: "gateway-1", SandboxID: "sandbox-1", Method: "POST", Scheme: "http", Host: "tool.example", Path: "/rpc", Port: 8080}, LatencyMs: 9}
	r.BoundaryEvidence = map[string]string{"producer": "openshell_middleware"}
	return r
}

func middlewareResponseRecord(a req.Record) req.Record {
	r := a
	r.ID = uuid.NewString()
	r.MiddlewareAuthorization = nil
	r.ReturnedDisposition = req.ActionUnspecified
	r.DispositionReason, r.DecidingCFIdentity = "", ""
	r.SubmittedForm = req.CapturedForm{}
	r.MiddlewareResponseObservation = &req.MiddlewareResponseObservation{Context: a.MiddlewareAuthorization.Context, AuthorizationRecordID: a.ID, StartedAt: a.RecordedAt, CompletedAt: a.RecordedAt.Add(time.Second), LatencyMs: 1000, StatusCode: 200, Terminal: "MIDDLEWARE_SESSION_END_REASON_NORMAL", BodyObserved: true, StreamComplete: true, ResponseForm: &req.CapturedForm{ContentType: "text/plain", Body: []byte("reply"), OriginalBodyBytes: 5}}
	return r
}

func TestMiddlewareDomainValidation(t *testing.T) {
	for _, r := range []req.Record{middlewareAuthorizationRecord(), middlewareResponseRecord(middlewareAuthorizationRecord())} {
		got, err := auditcodec.Validate(r)
		if err != nil || !reflect.DeepEqual(got, r) {
			t.Fatalf("domain validation: %+v %v", got, err)
		}
	}
}

func TestMiddlewareAuthorizationValidation(t *testing.T) {
	for name, mutate := range map[string]func(*req.Record){
		"application":      func(r *req.Record) { r.AppliedOutcome = req.OutcomeAllowed },
		"upstream":         func(r *req.Record) { r.UpstreamInvocation = req.UpstreamAttempted },
		"mutation":         func(r *req.Record) { r.ModifiedForm = &req.CapturedForm{} },
		"injection":        func(r *req.Record) { r.InjectedForms = []req.CapturedForm{{}} },
		"provenance":       func(r *req.Record) { r.SubmittedForm.FabricOriginID = "fabric" },
		"negative capture": func(r *req.Record) { r.SubmittedForm.OriginalBodyBytes = -1 },
		"latency":          func(r *req.Record) { r.MiddlewareAuthorization.LatencyMs = -1 },
		"missing decision": func(r *req.Record) { r.ReturnedDisposition = req.ActionUnspecified },
		"trace":            func(r *req.Record) { r.TraceID = "" },
		"span":             func(r *req.Record) { r.SpanID = "" },
		"identity":         func(r *req.Record) { r.MASID = "" },
		"request ID":       func(r *req.Record) { r.MiddlewareAuthorization.Context.RequestID = "" },
		"unbounded ID":     func(r *req.Record) { r.MiddlewareAuthorization.Context.SandboxID = strings.Repeat("a", 257) },
		"invalid target":   func(r *req.Record) { r.MiddlewareAuthorization.Context.Port = 65536 },
	} {
		t.Run(name, func(t *testing.T) {
			r := middlewareAuthorizationRecord()
			mutate(&r)
			if _, err := auditcodec.Validate(r); err == nil {
				t.Fatal("invalid authorization accepted")
			}
		})
	}
	r := middlewareAuthorizationRecord()
	r.TraceID, r.SpanID, r.DestinationAgentID = "", "", ""
	r.MiddlewareAuthorization.Context = req.MiddlewareContext{}
	r.ReturnedDisposition, r.DegradationReason = req.ActionUnspecified, "local_validation"
	got, err := auditcodec.Validate(r)
	if err != nil || got.TraceID != "" || got.SpanID != "" || got.MiddlewareAuthorization.Context != (req.MiddlewareContext{}) {
		t.Fatalf("local rejection lost or fabricated refs: %+v %v", got, err)
	}
	for _, mutate := range []func(*req.Record){
		func(r *req.Record) { r.MASID = "" },
		func(r *req.Record) { r.SourceAgentID = "" },
	} {
		invalid := r
		mutate(&invalid)
		if _, err := auditcodec.Validate(invalid); err == nil {
			t.Fatal("local rejection without trusted MAS/source accepted")
		}
	}
	r.DegradationReason = "cf_unreachable"
	if _, err := auditcodec.Validate(r); err == nil {
		t.Fatal("unreferenced non-local rejection accepted")
	}
}

func TestMiddlewareResponseValidation(t *testing.T) {
	for name, mutate := range map[string]func(*req.Record){
		"decision":              func(r *req.Record) { r.ReturnedDisposition = req.ActionAllow },
		"outcome":               func(r *req.Record) { r.AppliedOutcome = req.OutcomeAllowed },
		"upstream":              func(r *req.Record) { r.UpstreamInvocation = req.UpstreamCompleted },
		"reason":                func(r *req.Record) { r.DispositionReason = "allowed" },
		"CF identity":           func(r *req.Record) { r.DecidingCFIdentity = "cf" },
		"degradation":           func(r *req.Record) { r.DegradationReason = "local_validation" },
		"top-level capture":     func(r *req.Record) { r.SubmittedForm.Body = []byte("reply") },
		"top-level length":      func(r *req.Record) { r.SubmittedForm.OriginalBodyBytes = 1 },
		"self link":             func(r *req.Record) { r.MiddlewareResponseObservation.AuthorizationRecordID = r.ID },
		"invalid link":          func(r *req.Record) { r.MiddlewareResponseObservation.AuthorizationRecordID = "invalid" },
		"timestamp":             func(r *req.Record) { r.MiddlewareResponseObservation.CompletedAt = r.RecordedAt.Add(-time.Second) },
		"latency":               func(r *req.Record) { r.MiddlewareResponseObservation.LatencyMs = -1 },
		"status":                func(r *req.Record) { r.MiddlewareResponseObservation.StatusCode = 600 },
		"terminal":              func(r *req.Record) { r.MiddlewareResponseObservation.Terminal = "" },
		"unreported completion": func(r *req.Record) { r.MiddlewareResponseObservation.Terminal = "not_reported" },
		"failed completion":     func(r *req.Record) { r.MiddlewareResponseObservation.Terminal = "stream_error" },
		"abnormal completion": func(r *req.Record) {
			r.MiddlewareResponseObservation.Terminal = "MIDDLEWARE_SESSION_END_REASON_UPSTREAM_DISCONNECT"
		},
		"headers falsely complete": func(r *req.Record) {
			r.MiddlewareResponseObservation.BodyObserved = false
			r.MiddlewareResponseObservation.ResponseForm = nil
		},
		"capture not observed": func(r *req.Record) { r.MiddlewareResponseObservation.BodyObserved = false },
		"capture provenance":   func(r *req.Record) { r.MiddlewareResponseObservation.ResponseForm.FabricOriginAttestation = "invented" },
		"capture length":       func(r *req.Record) { r.MiddlewareResponseObservation.ResponseForm.OriginalBodyBytes = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			r := middlewareResponseRecord(middlewareAuthorizationRecord())
			mutate(&r)
			if _, err := auditcodec.Validate(r); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
}

func TestMiddlewarePublishedRoundTrip(t *testing.T) {
	a := middlewareAuthorizationRecord()
	rejected := a
	rejected.TraceID, rejected.SpanID, rejected.DestinationAgentID = "", "", ""
	rejected.ReturnedDisposition, rejected.DegradationReason = req.ActionUnspecified, "local_validation"
	rejected.MiddlewareAuthorization = &req.MiddlewareAuthorization{}
	response := middlewareResponseRecord(a)
	typedAuth, typedResponse := a, response
	typedAuth.Direction, typedAuth.DestinationID = new(req.DirectionRequest), new(a.DestinationAgentID)
	typedResponse.Direction, typedResponse.DestinationID = new(req.DirectionResponse), new(response.DestinationAgentID)

	for name, r := range map[string]req.Record{
		"legacy authorization": a,
		"legacy response":      response,
		"typed authorization":  typedAuth,
		"typed response":       typedResponse,
		"local rejection":      rejected,
	} {
		t.Run(name, func(t *testing.T) {
			wire := auditcodec.ToProto(r)
			if err := cfaudit.ValidateProxyRecord(wire); err != nil {
				t.Fatal(err)
			}
			got, err := auditcodec.FromProto(wire)
			if err != nil || !reflect.DeepEqual(got, r) {
				t.Fatalf("round trip: %+v %v", got, err)
			}
		})
	}
}
func TestMiddlewareWireRejectsMissingContextAndTimes(t *testing.T) {
	for _, change := range []func(*api.AuditRecord){
		func(r *api.AuditRecord) { r.GetMiddlewareResponseObservation().Context = nil },
		func(r *api.AuditRecord) { r.GetMiddlewareResponseObservation().StartedAt = nil },
		func(r *api.AuditRecord) { r.GetMiddlewareResponseObservation().CompletedAt = nil },
		func(r *api.AuditRecord) { r.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED },
	} {
		wire := auditcodec.ToProto(middlewareResponseRecord(middlewareAuthorizationRecord()))
		change(wire)
		if _, err := auditcodec.FromProto(wire); err == nil {
			t.Fatal("invalid middleware wire accepted")
		}
	}
	r := middlewareAuthorizationRecord()
	r.MiddlewareResponseObservation = middlewareResponseRecord(middlewareAuthorizationRecord()).MiddlewareResponseObservation
	if _, err := auditcodec.Validate(r); err == nil {
		t.Fatal("mixed variants accepted")
	}
}
