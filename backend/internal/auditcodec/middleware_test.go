package auditcodec

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func middlewareAuthorizationRecord() req.Record {
	r := authorizationRecord()
	r.Authorization = nil
	r.Protocol, r.Route = "http", "/rpc"
	r.SubmittedForm = req.CapturedForm{ContentType: "application/json", Body: []byte(`{"token":"[REDACTED]"}`), OriginalBodyBytes: 30, Redacted: true}
	r.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "request-1", GatewayID: "gateway-1", SandboxID: "sandbox-1", Method: "POST", Scheme: "http", Host: "tool.example", Path: "/rpc", Port: 8080}, LatencyMs: 9}
	r.BoundaryEvidence = map[string]string{"producer": "openshell_middleware"}
	return r
}

func middlewareResponseRecord() req.Record {
	a := middlewareAuthorizationRecord()
	r := a
	r.ID = uuid.NewString()
	r.MiddlewareAuthorization = nil
	r.ReturnedDisposition = req.ActionUnspecified
	r.SubmittedForm = req.CapturedForm{}
	r.MiddlewareResponseObservation = &req.MiddlewareResponseObservation{Context: a.MiddlewareAuthorization.Context, AuthorizationRecordID: a.ID, StartedAt: a.RecordedAt, CompletedAt: a.RecordedAt.Add(time.Second), LatencyMs: 1000, StatusCode: 200, Terminal: "MIDDLEWARE_SESSION_END_REASON_NORMAL", BodyObserved: true, StreamComplete: true, ResponseForm: &req.CapturedForm{ContentType: "text/plain", Body: []byte("reply"), OriginalBodyBytes: 5}}
	return r
}

func TestMiddlewareRoundTrip(t *testing.T) {
	a, response := middlewareAuthorizationRecord(), middlewareResponseRecord()
	headers := middlewareResponseRecord()
	headers.MiddlewareResponseObservation.ResponseForm = nil
	headers.MiddlewareResponseObservation.BodyObserved = false
	headers.MiddlewareResponseObservation.StreamComplete = false
	headers.MiddlewareResponseObservation.Terminal = "not_reported"
	for _, r := range []req.Record{a, response, headers} {
		for _, jsonWire := range []bool{false, true} {
			encoded := ToProto(r)
			decoded := &api.AuditRecord{}
			if jsonWire {
				data, err := protojson.Marshal(encoded)
				if err != nil {
					t.Fatal(err)
				}
				if err := protojson.Unmarshal(data, decoded); err != nil {
					t.Fatal(err)
				}
			} else {
				data, err := proto.Marshal(encoded)
				if err != nil {
					t.Fatal(err)
				}
				if err := proto.Unmarshal(data, decoded); err != nil {
					t.Fatal(err)
				}
			}
			got, err := FromProto(decoded)
			if err != nil || !reflect.DeepEqual(got, r) {
				t.Fatalf("middleware roundtrip json=%v: %+v, %v; want %+v", jsonWire, got, err, r)
			}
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
			if _, err := FromProto(ToProto(r)); err == nil {
				t.Fatal("invalid authorization accepted")
			}
		})
	}
	r := middlewareAuthorizationRecord()
	r.TraceID, r.SpanID, r.DestinationAgentID = "", "", ""
	r.MiddlewareAuthorization.Context = req.MiddlewareContext{}
	r.ReturnedDisposition, r.DegradationReason = req.ActionUnspecified, "local_validation"
	got, err := FromProto(ToProto(r))
	if err != nil || got.TraceID != "" || got.SpanID != "" || got.MiddlewareAuthorization.Context != (req.MiddlewareContext{}) {
		t.Fatalf("local rejection lost or fabricated refs: %+v %v", got, err)
	}
	for _, mutate := range []func(*req.Record){
		func(r *req.Record) { r.MASID = "" },
		func(r *req.Record) { r.SourceAgentID = "" },
	} {
		invalid := r
		mutate(&invalid)
		if _, err := FromProto(ToProto(invalid)); err == nil {
			t.Fatal("local rejection without trusted MAS/source accepted")
		}
	}
	r.DegradationReason = "cf_unreachable"
	if _, err := FromProto(ToProto(r)); err == nil {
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
			r := middlewareResponseRecord()
			mutate(&r)
			if _, err := FromProto(ToProto(r)); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
}

func TestMiddlewareRejectedRouteRoundTrip(t *testing.T) {
	for _, referenced := range []bool{false, true} {
		input := mediation.Input{Metadata: mediation.Metadata{MASID: "canonical-mas", SourceAgentID: "canonical-source", Transport: "http", Extra: map[string]string{"ioc.adapter": "openshell_middleware"}}}
		if referenced {
			input.TraceID, input.SpanID = "0123456789abcdef0123456789abcdef", "0123456789abcdef"
		}
		decision, _ := (mediation.Service{}).RejectAuthorization(input, errors.New("unregistered route"))
		r := decision.Record
		r.RecordedAt = r.RecordedAt.UTC()
		r.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "request-1", GatewayID: "gateway", SandboxID: "sandbox", Method: "POST", Scheme: "https", Host: "unknown.example", Port: 443, Path: "/unknown"}}
		got, err := FromProto(ToProto(r))
		if err != nil || !reflect.DeepEqual(got, r) {
			t.Fatalf("rejected route roundtrip referenced=%v: %+v %v", referenced, got, err)
		}
		if got.DestinationAgentID != "" || len(got.SubmittedForm.Body) != 0 || got.TraceID != input.TraceID || got.SpanID != input.SpanID {
			t.Fatalf("rejected route fabricated destination/activity/content: %+v", got)
		}
	}
}

func TestMiddlewareDedicatedResponseCaptureNeedsNoTopLevelForm(t *testing.T) {
	r := middlewareResponseRecord()
	encoded := ToProto(r)
	encoded.SubmittedForm = nil
	got, err := FromProto(encoded)
	if err != nil || !reflect.DeepEqual(got.MiddlewareResponseObservation, r.MiddlewareResponseObservation) || len(got.SubmittedForm.Body) != 0 {
		t.Fatalf("dedicated response capture lost: %+v %v", got, err)
	}
}

func TestAuditWireFieldNumbersRemainCompatible(t *testing.T) {
	fields := (&api.AuditRecord{}).ProtoReflect().Descriptor().Fields()
	for name, number := range map[string]int{"authorization": 24, "response_observation": 25, "boundary_evidence": 26, "middleware_authorization": 27, "middleware_response_observation": 28} {
		field := fields.ByNumber(protoreflect.FieldNumber(number))
		if field == nil || string(field.Name()) != name {
			t.Fatalf("wire field %d changed: %v", number, field)
		}
	}
}
