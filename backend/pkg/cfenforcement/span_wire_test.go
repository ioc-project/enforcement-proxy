package cfenforcement

import (
	"context"
	"net"
	"testing"
	"time"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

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
			payload := (<-provider.requests).GetPayload()
			if payload.GetMasId() != input.MASID || payload.GetSourceAgentId() != input.SourceAgentID || payload.GetDestinationAgentId() != input.DestinationAgentID || payload.GetTraceId() != input.TraceID || payload.GetSpanId() != input.SpanID {
				t.Fatalf("wire reference changed: %v", payload)
			}
		})
	}
}
