// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	api "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"google.golang.org/protobuf/proto"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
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
	return req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", Protocol: "http", Extra: map[string]string{KeyTransport: TransportHTTP}, BoundaryEvidence: map[string]string{"publisher": "proxy"}, SubmittedForm: req.CapturedForm{ContentType: "text/plain", Body: []byte{0, 1, 2}, OriginalBodyBytes: 3}, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled}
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
			client, ok := NewForClient(rpc, time.Second).(AuditClient)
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

func (f *fakeRPC) GetDisposition(_ context.Context, in *cfpb.GetDispositionRequest, _ ...grpc.CallOption) (*cfpb.GetDispositionResponse, error) {
	f.got = in
	return f.response, nil
}
func TestDispositionActionMapping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wire   cfpb.GetDispositionResponse_Action
		action req.Action
		err    error
	}{
		{"modify", cfpb.GetDispositionResponse_ACTION_MODIFY, req.ActionModify, nil},
		{"unknown", cfpb.GetDispositionResponse_Action(99), req.ActionUnspecified, ErrUnsupportedAction},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: tc.wire}}
			got, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{Extra: map[string]string{KeyTransport: TransportHTTP}})
			if !errors.Is(err, tc.err) || (err == nil && got != tc.action) {
				t.Fatalf("action=%q err=%v", got, err)
			}
		})
	}
}

func TestDialFailsWhenCFIsUnreachable(t *testing.T) {
	_, err := Dial(context.Background(), Config{Address: "127.0.0.1:1", AllowPlaintext: true, Timeout: 50 * time.Millisecond})
	if err == nil {
		t.Fatal("expected unreachable CF dial to fail")
	}
}

func TestRetryingClientRecoversWhenCFBecomesReachable(t *testing.T) {
	attempts := 0
	client := &retryingClient{dial: func(context.Context, Config) (Client, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("connection refused")
		}
		return fakeClient{action: req.ActionAllow}, nil
	}}
	if _, err := client.GetDisposition(context.Background(), Request{Extra: map[string]string{KeyTransport: TransportHTTP}}); status.Code(err) != codes.Unavailable {
		t.Fatalf("first error=%v", err)
	}
	got, err := client.GetDisposition(context.Background(), Request{Extra: map[string]string{KeyTransport: TransportHTTP}})
	if err != nil || got != req.ActionAllow || attempts != 2 {
		t.Fatalf("action=%q err=%v attempts=%d", got, err, attempts)
	}
}

type fakeClient struct{ action req.Action }

func (f fakeClient) GetDisposition(context.Context, Request) (req.Action, error) {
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
			client := NewForClient(cfpb.NewEnforcementClient(conn), time.Second)
			input := Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "2222222222222222", Extra: map[string]string{KeyTransport: TransportHTTP}}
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
			if wire.GetExtra()[KeyTransport] != TransportHTTP || payload.GetMasId() != input.MASID || payload.GetSourceAgentId() != input.SourceAgentID || payload.GetDestinationAgentId() != input.DestinationAgentID || payload.GetTraceId() != input.TraceID || payload.GetSpanId() != input.SpanID {
				t.Fatalf("wire reference changed: %v", payload)
			}
		})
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
	if err := NewForClient(rpc, time.Second).(AuditClient).AppendAuditRecord(context.Background(), r); err != nil {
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
	_, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "trace", SpanID: "span", Extra: map[string]string{KeyTransport: TransportHTTP}})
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

func auditVariants() []req.Record {
	base := auditRecord()
	auth := base
	auth.ID = uuid.NewString()
	auth.SubmittedForm = req.CapturedForm{ContentType: "application/json"}
	auth.ReturnedDisposition = req.ActionAllow
	auth.AppliedOutcome = req.OutcomeUnspecified
	auth.UpstreamInvocation = req.UpstreamUnspecified
	auth.Authorization = &req.AuthorizationContext{EvaluationID: uuid.NewString(), MessageID: "message", SendTraceID: base.TraceID, SendSpanID: base.SpanID, LatencyMs: 5}
	reply := auth
	reply.ID = uuid.NewString()
	reply.Authorization = nil
	reply.ReturnedDisposition = req.ActionUnspecified
	reply.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: auth.ID, Authorization: *auth.Authorization, StartedAt: base.RecordedAt, CompletedAt: base.RecordedAt.Add(time.Second), LatencyMs: 1000, ResponseForm: &req.CapturedForm{}}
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

func TestPublishedAuditConversionPreservesAllVariants(t *testing.T) {

	for _, response := range []bool{false, true} {
		r := auditVariants()[1]
		r.Authorization = nil
		r.Protocol, r.Route = "http", "/rpc"
		ctx := req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "request", GatewayID: "gateway", SandboxID: "sandbox", Method: "POST", Scheme: "https", Host: "tool.example", Path: "/rpc", Port: 443}
		if response {
			r.ReturnedDisposition = req.ActionUnspecified
			r.SubmittedForm = req.CapturedForm{}
			r.MiddlewareResponseObservation = &req.MiddlewareResponseObservation{Context: ctx, AuthorizationRecordID: uuid.NewString(), StartedAt: r.RecordedAt, CompletedAt: r.RecordedAt.Add(time.Second), LatencyMs: 1000, StatusCode: 200, Terminal: "not_reported"}
		} else {
			r.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: ctx}
		}
		if _, err := auditcodec.Validate(r); err != nil {
			t.Fatalf("invalid local middleware fixture: %v", err)
		}
		wire, err := auditRequest(r)
		if err != nil {
			t.Fatalf("middleware variant response=%v rejected: %v", response, err)
		}
		restored, err := auditcodec.FromProto(wire.Record)
		if err != nil || !reflect.DeepEqual(restored, r) {
			t.Fatalf("middleware round trip lost evidence: %+v %v", restored, err)
		}
		rpc := &fakeRPC{append: func(_ context.Context, got *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
			if !proto.Equal(got, wire) {
				t.Fatal("append changed middleware evidence")
			}
			return &cfpb.AppendAuditRecordResponse{AuditRecordId: got.Record.AuditRecordId}, nil
		}}
		if err := NewForClient(rpc, time.Second).(AuditClient).AppendAuditRecord(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}

	for _, record := range auditVariants() {
		wire, err := auditRequest(record)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := protojson.Marshal(wire.Record)
		if err != nil {
			t.Fatal(err)
		}
		restored := new(api.AuditRecord)
		if err = protojson.Unmarshal(encoded, restored); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(restored, auditcodec.ToProto(record)) {
			t.Fatalf("conversion lost fields/presence: %v", restored)
		}
	}
}

func TestAuditInvalidOrOversizedRecordsNeverReachCF(t *testing.T) {
	for _, change := range []func(*req.Record){
		func(r *req.Record) {
			r.SubmittedForm.Body = make([]byte, MaxAuditCaptureBytes+1)
			r.SubmittedForm.OriginalBodyBytes = int64(len(r.SubmittedForm.Body))
		},
		func(r *req.Record) { r.Extra = map[string]string{"large": strings.Repeat("x", MaxAuditRequestBytes)} },
	} {
		r := auditRecord()
		change(&r)
		rpc := &fakeRPC{append: func(context.Context, *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
			t.Fatal("invalid record reached CF")
			return nil, nil
		}}
		if err := NewForClient(rpc, time.Second).(AuditClient).AppendAuditRecord(context.Background(), r); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("got %v", err)
		}
	}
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
func TestAuditAndDispositionShareConnectionAndCallerBudget(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	provider := &auditContractServer{}
	cfpb.RegisterEnforcementServer(server, provider)
	go server.Serve(listener)
	defer server.Stop()
	c := NewRetryingClient(Config{Address: listener.Addr().String(), AllowPlaintext: true, Timeout: time.Second})
	defer c.Close()
	var dials atomic.Int32
	c.dial = func(ctx context.Context, cfg Config) (Client, error) { dials.Add(1); return Dial(ctx, cfg) }
	if _, err = c.GetDisposition(context.Background(), Request{Extra: map[string]string{KeyTransport: TransportHTTP}}); err != nil {
		t.Fatal(err)
	}
	provider.block.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err = c.AppendAuditRecord(ctx, auditRecord()); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("lost caller deadline: %v", err)
	}
	if time.Since(started) > 300*time.Millisecond {
		t.Fatal("audit reset caller timeout")
	}
	provider.block.Store(false)
	if err = c.AppendAuditRecord(context.Background(), auditRecord()); err != nil {
		t.Fatal(err)
	}
	if dials.Load() != 1 {
		t.Fatalf("RPCs used %d dials", dials.Load())
	}
	_ = c.Close()
	if err = c.AppendAuditRecord(context.Background(), auditRecord()); status.Code(err) != codes.Unavailable {
		t.Fatalf("closed client: %v", err)
	}
}
func TestSharedCFEnvironmentConfiguration(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": " cf:9003 ", "CF_ENFORCEMENT_TIMEOUT": "50ms", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true"}
	c, err := ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil || c.Address != "cf:9003" || c.Timeout != 50*time.Millisecond || !c.AllowPlaintext {
		t.Fatalf("%+v %v", c, err)
	}
	for k, v := range map[string]string{"CF_ENFORCEMENT_TIMEOUT": "0s", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "maybe"} {
		old := env[k]
		env[k] = v
		if _, err = ConfigFromEnv(func(k string) string { return env[k] }); err == nil {
			t.Fatal("invalid config accepted")
		}
		env[k] = old
	}
	defaults, err := ConfigFromEnv(func(string) string { return "" })
	if err != nil || defaults.AllowPlaintext || defaults.Timeout != 2*time.Second {
		t.Fatalf("defaults=%+v %v", defaults, err)
	}
	if err = NewRetryingClient(defaults).AppendAuditRecord(context.Background(), auditRecord()); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("unconfigured client acknowledged: %v", err)
	}
}

func TestCFNAlreadyExistsCannotBeDeliverySuccess(t *testing.T) {
	rpc := &fakeRPC{append: func(context.Context, *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
		return nil, status.Error(codes.AlreadyExists, "unexpected old server")
	}}
	err := NewForClient(rpc, time.Second).(AuditClient).AppendAuditRecord(context.Background(), auditRecord())
	if status.Code(err) != codes.Unknown {
		t.Fatalf("unexpected CF duplicate can masquerade as delivery: %v", err)
	}
}

func TestCancelledAuditNeverStartsADial(t *testing.T) {
	c := NewRetryingClient(Config{Address: "cf:9003"})
	defer c.Close()
	started := make(chan struct{}, 1)
	c.dial = func(context.Context, Config) (Client, error) {
		started <- struct{}{}
		return nil, errors.New("should not dial")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.AppendAuditRecord(ctx, auditRecord()); status.Code(err) != codes.Canceled {
		t.Fatalf("canceled audit: %v", err)
	}
	select {
	case <-started:
		t.Fatal("canceled append started a connection attempt")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestAuditCallerDeadlineIsIndependentOfDispositionTimeout(t *testing.T) {
	rpc := &fakeRPC{append: func(ctx context.Context, in *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 50*time.Millisecond {
			t.Error("audit RPC inherited the shorter disposition timeout")
		}
		return &cfpb.AppendAuditRecordResponse{AuditRecordId: in.Record.AuditRecordId}, nil
	}}
	for _, retrying := range []bool{false, true} {
		t.Run(fmt.Sprint(retrying), func(t *testing.T) {
			direct := NewForClient(rpc, 5*time.Millisecond)
			var audit AuditClient = direct.(AuditClient)
			if retrying {
				client := NewRetryingClient(Config{Address: "cf:9003", Timeout: 5 * time.Millisecond})
				defer client.Close()
				client.dial = func(context.Context, Config) (Client, error) { return direct, nil }
				audit = client
			}
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			if err := audit.AppendAuditRecord(ctx, auditRecord()); err != nil {
				t.Fatal(err)
			}
		})
	}
}
