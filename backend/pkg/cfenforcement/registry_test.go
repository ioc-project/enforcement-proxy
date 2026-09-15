package cfenforcement

import (
	"context"
	"errors"
	"testing"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func TestRegisteredExtraKeysReachTheWire(t *testing.T) {
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}}
	extra := map[string]string{
		KeyTransport:       TransportSLIM,
		KeyItemKind:        ItemKindL9Message,
		KeySLIMSource:      "acme/prod/triage",
		KeySLIMDestination: "acme/prod/remediation",
		KeySLIMSessionID:   "session-7",
		KeyL9EpisodeURN:    "urn:l9:episode:abc",
	}
	got, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{MASID: "mas", TraceID: "trace", Extra: extra})
	if err != nil || got != req.ActionAllow {
		t.Fatalf("result %q: %v", got, err)
	}
	for key, want := range extra {
		if rpc.got.GetExtra()[key] != want {
			t.Fatalf("key %q = %q, want %q", key, rpc.got.GetExtra()[key], want)
		}
	}
}

// An unregistered key is a defect (ADR 0031), so it must fail the submit rather
// than travel to CF as an untyped side channel or be dropped without trace.
func TestUnregisteredExtraKeyIsRefusedNotDropped(t *testing.T) {
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}}
	_, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{Extra: map[string]string{"ioc.slim.nickname": "triage"}})
	if !errors.Is(err, ErrUnregisteredExtraKey) {
		t.Fatalf("err=%v, want ErrUnregisteredExtraKey", err)
	}
	if rpc.got != nil {
		t.Fatal("submit reached CF despite an unregistered key")
	}
}

func TestEmptyExtraStaysNilOnTheWire(t *testing.T) {
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}}
	if _, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{Extra: map[string]string{}}); err != nil {
		t.Fatalf("err=%v", err)
	}
	if rpc.got.GetExtra() != nil {
		t.Fatalf("extra=%#v, want nil", rpc.got.GetExtra())
	}
}

func TestIsRegisteredKey(t *testing.T) {
	for _, key := range []string{KeyTransport, KeyItemKind, KeySLIMSource, KeySLIMDestination, KeySLIMSessionID, KeySLIMChannel, KeyL9EpisodeURN} {
		if !IsRegisteredKey(key) {
			t.Fatalf("%q should be registered", key)
		}
	}
	for _, key := range []string{"", "transport", "ioc.transport.extra", "ioc.slim.source "} {
		if IsRegisteredKey(key) {
			t.Fatalf("%q should not be registered", key)
		}
	}
}
