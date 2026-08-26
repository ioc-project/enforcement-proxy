package cfenforcement

import (
	"context"
	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"testing"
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
	got, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "trace"})
	if err != nil || got != req.ActionAllow {
		t.Fatalf("result %q: %v", got, err)
	}
	if rpc.got.GetExtra() != nil || rpc.got.GetPayload().GetMasId() != "mas" || rpc.got.GetPayload().GetTraceId() != "trace" {
		t.Fatalf("unexpected mapping %#v", rpc.got)
	}
}
func TestRecognizesDeferredAction(t *testing.T) {
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_MODIFY}}
	got, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{})
	if err != nil || got != req.ActionModify {
		t.Fatalf("result %q: %v", got, err)
	}
}
