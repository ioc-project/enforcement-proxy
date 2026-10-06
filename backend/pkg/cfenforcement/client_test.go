package cfenforcement

import (
	"context"
	"errors"
	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
	"time"
)

type fakeRPC struct {
	got      *cfpb.GetDispositionRequest
	response *cfpb.GetDispositionResponse
}

func (f *fakeRPC) GetDisposition(_ context.Context, in *cfpb.GetDispositionRequest, _ ...grpc.CallOption) (*cfpb.GetDispositionResponse, error) {
	f.got = in
	return f.response, nil
}
func TestMapsOnlyPublishedReferenceFields(t *testing.T) {
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}}
	got, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "trace", SpanID: "activity-span", Extra: map[string]string{KeyTransport: TransportHTTP}})
	if err != nil || got != req.ActionAllow {
		t.Fatalf("result %q: %v", got, err)
	}
	if rpc.got.GetExtra()[KeyTransport] != TransportHTTP ||
		rpc.got.GetPayload().GetMasId() != "mas" ||
		rpc.got.GetPayload().GetSourceAgentId() != "source" ||
		rpc.got.GetPayload().GetDestinationAgentId() != "destination" ||
		rpc.got.GetPayload().GetTraceId() != "trace" || rpc.got.GetPayload().GetSpanId() != "activity-span" {
		t.Fatalf("unexpected mapping %#v", rpc.got)
	}
}
func TestRecognizesDeferredAction(t *testing.T) {
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_MODIFY}}
	got, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{Extra: map[string]string{KeyTransport: TransportHTTP}})
	if err != nil || got != req.ActionModify {
		t.Fatalf("result %q: %v", got, err)
	}
}

func TestRejectsUnknownActionExplicitly(t *testing.T) {
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_Action(99)}}
	_, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{Extra: map[string]string{KeyTransport: TransportHTTP}})
	if !errors.Is(err, ErrUnsupportedAction) {
		t.Fatalf("error = %v, want ErrUnsupportedAction", err)
	}
}

func TestDialFailsWhenCFIsUnreachable(t *testing.T) {
	_, err := Dial(context.Background(), Config{Address: "127.0.0.1:1", AllowPlaintext: true, Timeout: 50 * time.Millisecond})
	if err == nil {
		t.Fatal("expected unreachable CF dial to fail")
	}
}

func TestRetryingClientClassifiesStartupDialFailureAsUnavailable(t *testing.T) {
	client := &retryingClient{dial: func(context.Context, Config) (Client, error) {
		return nil, errors.New("connection refused")
	}}
	_, err := client.GetDisposition(context.Background(), Request{Extra: map[string]string{KeyTransport: TransportHTTP}})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("status=%s err=%v", status.Code(err), err)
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
