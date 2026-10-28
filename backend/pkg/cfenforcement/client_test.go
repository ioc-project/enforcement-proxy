package cfenforcement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type fakeRPC struct {
	got      *cfpb.GetDispositionRequest
	response *cfpb.GetDispositionResponse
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

func TestPendingAuditClientLogsWithoutExposingCapturedContent(t *testing.T) {
	var output bytes.Buffer
	client := NewPendingAuditClient(slog.New(slog.NewJSONHandler(&output, nil)))
	err := client.AppendAuditRecord(context.Background(), req.Record{ID: "audit-id", SubmittedForm: req.CapturedForm{Body: []byte("captured-secret")}})
	if err != nil {
		t.Fatal(err)
	}
	log := output.String()
	if !strings.Contains(log, "not implemented") || !strings.Contains(log, "audit-id") || strings.Contains(log, "captured-secret") {
		t.Fatalf("unexpected pending audit log: %s", log)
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
