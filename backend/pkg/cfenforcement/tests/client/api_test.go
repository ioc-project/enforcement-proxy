// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cfenforcement "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/google/uuid"
	cfpb "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRPC struct {
	cfpb.EnforcementClient
	got      *cfpb.GetDispositionRequest
	response *cfpb.GetDispositionResponse
	append   func(context.Context, *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error)
}

func (f *fakeRPC) AppendAuditRecord(ctx context.Context, in *cfpb.AppendAuditRecordRequest, _ ...grpc.CallOption) (*cfpb.AppendAuditRecordResponse, error) {
	return f.append(ctx, in)
}

func auditRecord() req.Record {
	return req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", Protocol: "http", Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}, BoundaryEvidence: map[string]string{"publisher": "proxy"}, SubmittedForm: req.CapturedForm{ContentType: "text/plain", Body: []byte{0, 1, 2}, OriginalBodyBytes: 3}, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled}
}

func (f *fakeRPC) GetDisposition(_ context.Context, in *cfpb.GetDispositionRequest, _ ...grpc.CallOption) (*cfpb.GetDispositionResponse, error) {
	f.got = in
	return f.response, nil
}

type fakeClient struct{ action req.Action }

func (f fakeClient) GetDisposition(context.Context, cfenforcement.Request) (req.Action, error) {
	return f.action, nil
}

func (fakeClient) Close() error { return nil }

type spanContractServer struct {
	cfpb.UnimplementedEnforcementServer
	requests chan *cfpb.GetDispositionRequest
	action   cfpb.GetDispositionResponse_Action
}

func (s *spanContractServer) GetDisposition(_ context.Context, r *cfpb.GetDispositionRequest) (*cfpb.GetDispositionResponse, error) {
	s.requests <- r
	return &cfpb.GetDispositionResponse{Action: s.action}, nil
}

func auditVariants() []req.Record {
	base := auditRecord()
	auth := base
	auth.ID = uuid.NewString()
	auth.SubmittedForm = req.CapturedForm{ContentType: "application/json"}
	auth.ReturnedDisposition = req.ActionAllow
	auth.AppliedOutcome = req.OutcomeUnspecified
	auth.UpstreamInvocation = req.UpstreamUnspecified
	auth.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "request", GatewayID: "gateway", SandboxID: "sandbox", Method: "POST", Scheme: "https", Host: "worker", Path: "/a2a", Port: 443}, LatencyMs: 5}
	reply := auth
	reply.ID = uuid.NewString()
	reply.MiddlewareAuthorization = nil
	reply.ReturnedDisposition = req.ActionUnspecified
	reply.MiddlewareResponseObservation = &req.MiddlewareResponseObservation{AuthorizationRecordID: auth.ID, Context: auth.MiddlewareAuthorization.Context, StartedAt: base.RecordedAt, CompletedAt: base.RecordedAt.Add(time.Second), LatencyMs: 1000, StatusCode: 200, Terminal: "MIDDLEWARE_SESSION_END_REASON_NORMAL", BodyObserved: true, StreamComplete: true, ResponseForm: &req.CapturedForm{}}
	modified := base
	modified.ID = uuid.NewString()
	modified.ReturnedDisposition = req.ActionModify
	modified.AppliedOutcome = req.OutcomeAllowed
	modified.UpstreamInvocation = req.UpstreamCompleted
	modified.ModifiedForm = &req.CapturedForm{Body: []byte("modified"), OriginalBodyBytes: 8}
	injected := modified
	injected.ID = uuid.NewString()
	injected.ModifiedForm = nil
	injected.ReturnedDisposition = req.ActionInject
	injected.InjectedForms = []req.CapturedForm{{Body: []byte("injected"), OriginalBodyBytes: 8, FabricOriginID: "CF", FabricOriginAttestation: "assertion"}}
	rejected := base
	rejected.ID = uuid.NewString()
	rejected.TraceID = ""
	rejected.SpanID = ""
	rejected.ReturnedDisposition = req.ActionUnspecified
	rejected.AppliedOutcome = req.OutcomeDegraded
	rejected.DegradationReason = "local_validation"
	return []req.Record{base, auth, reply, modified, injected, rejected}
}

type auditContractServer struct {
	cfpb.UnimplementedEnforcementServer
	block atomic.Bool
}

func (s *auditContractServer) GetDisposition(context.Context, *cfpb.GetDispositionRequest) (*cfpb.GetDispositionResponse, error) {
	return &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}, nil
}

func (s *auditContractServer) AppendAuditRecord(ctx context.Context, r *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
	if s.block.Load() {
		<-ctx.Done()
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	return &cfpb.AppendAuditRecordResponse{AuditRecordId: r.Record.AuditRecordId}, nil
}

func TestAuditAppendUsesPublishedTypesAndChecksReceipt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		receipt string
		failure codes.Code
	}{
		{"committed", "same", codes.OK}, {"missing receipt", "", codes.Unknown}, {"wrong receipt", "other", codes.Unknown},
		{"unavailable", "", codes.Unavailable}, {"conflict", "", codes.InvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := auditRecord()
			calls := 0
			rpc := &fakeRPC{append: func(ctx context.Context, in *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
				calls++
				wire, _ := protojson.Marshal(in.Record)
				local, _ := protojson.Marshal(auditcodec.ToProto(record))
				var a, b any
				_ = json.Unmarshal(wire, &a)
				_ = json.Unmarshal(local, &b)
				if !reflect.DeepEqual(a, b) {
					t.Fatalf("record changed in conversion: %s / %s", wire, local)
				}
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Second {
					t.Fatal("missing bounded RPC deadline")
				}
				if tc.name == "unavailable" || tc.name == "conflict" {
					return nil, status.Error(tc.failure, "CF rejected")
				}
				id := tc.receipt
				if id == "same" {
					id = record.ID
				}
				return &cfpb.AppendAuditRecordResponse{AuditRecordId: id}, nil
			}}
			client, ok := cfenforcement.NewForClient(rpc, time.Second).(cfenforcement.AuditClient)
			if !ok {
				t.Fatal("CF client does not implement published audit append")
			}
			err := client.AppendAuditRecord(context.Background(), record)
			if status.Code(err) != tc.failure || calls != 1 {
				t.Fatalf("code=%s calls=%d, want %s and one attempt", status.Code(err), calls, tc.failure)
			}
		})
	}
}

func TestAuditInvalidOrOversizedRecordsNeverReachCF(t *testing.T) {
	for _, change := range []func(*req.Record){
		func(r *req.Record) {
			r.SubmittedForm.Body = make([]byte, cfenforcement.MaxAuditCaptureBytes+1)
			r.SubmittedForm.OriginalBodyBytes = int64(len(r.SubmittedForm.Body))
		},
		func(r *req.Record) {
			r.Extra = map[string]string{"large": strings.Repeat("x", cfenforcement.MaxAuditRequestBytes)}
		},
	} {
		r := auditRecord()
		change(&r)
		rpc := &fakeRPC{append: func(context.Context, *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
			t.Fatal("invalid record reached CF")
			return nil, nil
		}}
		if err := cfenforcement.NewForClient(rpc, time.Second).(cfenforcement.AuditClient).AppendAuditRecord(context.Background(), r); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("got %v", err)
		}
	}
}

func TestCFNAlreadyExistsCannotBeDeliverySuccess(t *testing.T) {
	rpc := &fakeRPC{append: func(context.Context, *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
		return nil, status.Error(codes.AlreadyExists, "unexpected old server")
	}}
	err := cfenforcement.NewForClient(rpc, time.Second).(cfenforcement.AuditClient).AppendAuditRecord(context.Background(), auditRecord())
	if status.Code(err) != codes.Unknown {
		t.Fatalf("unexpected CF duplicate can masquerade as delivery: %v", err)
	}
}

func TestDispositionActionMapping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wire   cfpb.GetDispositionResponse_Action
		action req.Action
		err    error
	}{
		{"modify", cfpb.GetDispositionResponse_ACTION_MODIFY, req.ActionModify, nil},
		{"unknown", cfpb.GetDispositionResponse_Action(99), req.ActionUnspecified, cfenforcement.ErrUnsupportedAction},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: tc.wire}}
			got, err := cfenforcement.NewForClient(rpc, 0).GetDisposition(context.Background(), cfenforcement.Request{Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}})
			if !errors.Is(err, tc.err) || (err == nil && got != tc.action) {
				t.Fatalf("action=%q err=%v", got, err)
			}
		})
	}
}

func TestDialFailsWhenCFIsUnreachable(t *testing.T) {
	_, err := cfenforcement.Dial(context.Background(), cfenforcement.Config{Address: "127.0.0.1:1", AllowPlaintext: true, Timeout: 50 * time.Millisecond})
	if err == nil {
		t.Fatal("expected unreachable CF dial to fail")
	}
}

func TestDispositionCarriesRouteMetadata(t *testing.T) {
	for protocol, want := range map[string]cfpb.InteractionProtocol{
		"a2a":  cfpb.InteractionProtocol_INTERACTION_PROTOCOL_A2A,
		"mcp":  cfpb.InteractionProtocol_INTERACTION_PROTOCOL_MCP,
		"llm":  cfpb.InteractionProtocol_INTERACTION_PROTOCOL_LLM,
		"http": cfpb.InteractionProtocol_INTERACTION_PROTOCOL_UNSPECIFIED,
		"":     cfpb.InteractionProtocol_INTERACTION_PROTOCOL_UNSPECIFIED,
	} {
		t.Run(protocol, func(t *testing.T) {
			rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}}
			client := cfenforcement.NewForClient(rpc, time.Second)
			_, err := client.GetDisposition(context.Background(), cfenforcement.Request{
				SourceAgentID: "caller", DestinationAgentID: "target", Protocol: protocol,
				Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP},
			})
			if err != nil {
				t.Fatal(err)
			}
			p := rpc.got.GetPayload()
			if p.GetProtocol() != want || p.Direction == nil || p.GetDirection() != cfpb.Direction_DIRECTION_REQUEST || p.GetSourceAgentId() != "caller" || p.GetDestinationId() != "target" || p.GetDestinationAgentId() != p.GetDestinationId() {
				t.Fatalf("wrong request metadata: %v", p)
			}
		})
	}
}

func TestPublishedSpanSurvivesGRPCSerialization(t *testing.T) {
	field := (&cfpb.GetDispositionPayload{}).ProtoReflect().Descriptor().Fields().ByName("span_id")
	if field == nil || field.Number() != 5 {
		t.Fatal("linked CFN contract lacks published span_id field 5")
	}
	for _, action := range []cfpb.GetDispositionResponse_Action{cfpb.GetDispositionResponse_ACTION_ALLOW, cfpb.GetDispositionResponse_ACTION_BLOCK} {
		t.Run(action.String(), func(t *testing.T) {
			listener := bufconn.Listen(1 << 20)
			server := grpc.NewServer()
			provider := &spanContractServer{requests: make(chan *cfpb.GetDispositionRequest, 1), action: action}
			cfpb.RegisterEnforcementServer(server, provider)
			go server.Serve(listener)
			t.Cleanup(server.Stop)
			t.Cleanup(func() { _ = listener.Close() })
			conn, err := grpc.NewClient("passthrough:///cf-contract", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			client := cfenforcement.NewForClient(cfpb.NewEnforcementClient(conn), time.Second)
			input := cfenforcement.Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "2222222222222222", Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}}
			got, err := client.GetDisposition(context.Background(), input)
			want := req.ActionAllow
			if action == cfpb.GetDispositionResponse_ACTION_BLOCK {
				want = req.ActionBlock
			}
			if err != nil || got != want {
				t.Fatalf("action=%s err=%v", got, err)
			}
			wire := <-provider.requests
			payload := wire.GetPayload()
			if wire.GetExtra()[cfenforcement.KeyTransport] != cfenforcement.TransportHTTP || payload.GetMasId() != input.MASID || payload.GetSourceAgentId() != input.SourceAgentID || payload.GetDestinationAgentId() != input.DestinationAgentID || payload.GetTraceId() != input.TraceID || payload.GetSpanId() != input.SpanID {
				t.Fatalf("wire reference changed: %v", payload)
			}
		})
	}
}

func TestSharedCFEnvironmentConfiguration(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": " cf:9003 ", "CF_ENFORCEMENT_TIMEOUT": "50ms", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true"}
	c, err := cfenforcement.ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil || c.Address != "cf:9003" || c.Timeout != 50*time.Millisecond || !c.AllowPlaintext {
		t.Fatalf("%+v %v", c, err)
	}
	for k, v := range map[string]string{"CF_ENFORCEMENT_TIMEOUT": "0s", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "maybe"} {
		old := env[k]
		env[k] = v
		if _, err = cfenforcement.ConfigFromEnv(func(k string) string { return env[k] }); err == nil {
			t.Fatal("invalid config accepted")
		}
		env[k] = old
	}
	defaults, err := cfenforcement.ConfigFromEnv(func(string) string { return "" })
	if err != nil || defaults.AllowPlaintext || defaults.Timeout != 2*time.Second {
		t.Fatalf("defaults=%+v %v", defaults, err)
	}
	if err = cfenforcement.NewRetryingClient(defaults).AppendAuditRecord(context.Background(), auditRecord()); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("unconfigured client acknowledged: %v", err)
	}
}

func TestAuditClientLogsReceiptWithoutCapturedContent(t *testing.T) {
	var output bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(old)
	r := auditRecord()
	r.SubmittedForm = req.CapturedForm{Body: []byte("captured-secret"), OriginalBodyBytes: 15}
	rpc := &fakeRPC{append: func(_ context.Context, in *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
		return &cfpb.AppendAuditRecordResponse{AuditRecordId: in.Record.AuditRecordId}, nil
	}}
	if err := cfenforcement.NewForClient(rpc, time.Second).(cfenforcement.AuditClient).AppendAuditRecord(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), r.ID) || strings.Contains(output.String(), "captured-secret") {
		t.Fatal("audit log omitted receipt or exposed capture")
	}
}

func TestLogsExactPublishedExchange(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_BLOCK}}
	_, err := cfenforcement.NewForClient(rpc, 0).GetDisposition(context.Background(), cfenforcement.Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "trace", SpanID: "span", Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}})
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&output)
	var sent, received map[string]any
	if err := decoder.Decode(&sent); err != nil {
		t.Fatalf("missing request log: %v", err)
	}
	if err := decoder.Decode(&received); err != nil {
		t.Fatalf("missing response log: %v", err)
	}
	request, ok := sent["request"].(map[string]any)
	if !ok {
		t.Fatalf("request is not structured JSON: %v", sent)
	}
	payload := request["payload"].(map[string]any)
	if sent["stage"] != "cfn.request" || payload["span_id"] != rpc.got.Payload.SpanId || payload["mas_id"] != rpc.got.Payload.MasId || sent["source_agent_id"] != "source" {
		t.Fatalf("request log differs from wire: %v", sent)
	}
	response, ok := received["response"].(map[string]any)
	if !ok || received["stage"] != "cfn.response" || response["action"] != "ACTION_BLOCK" || response["modify"] != false || received["duration_ms"] == nil {
		t.Fatalf("response log: %v", received)
	}
}
