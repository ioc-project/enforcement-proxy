package cfenforcement

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
)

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
