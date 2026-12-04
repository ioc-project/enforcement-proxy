// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"context"
	"errors"
	cfenforcement "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"

	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cfpb "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
)

func TestRegisteredExtraKeysReachTheWire(t *testing.T) {
	rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}}
	extra := map[string]string{
		cfenforcement.KeyTransport:        cfenforcement.TransportHTTP,
		cfenforcement.KeyItemKind:         cfenforcement.ItemKindL9Message,
		cfenforcement.KeyAdapter:          cfenforcement.AdapterOpenShellMiddleware,
		cfenforcement.KeyObserveMessageID: "message-7",
		cfenforcement.KeyObserveSessionID: "session-7",
		cfenforcement.KeyL9EpisodeURN:     "urn:l9:episode:abc",
	}
	got, err := cfenforcement.NewForClient(rpc, 0).GetDisposition(context.Background(), cfenforcement.Request{MASID: "mas", TraceID: "trace", Extra: extra})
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
	_, err := cfenforcement.NewForClient(rpc, 0).GetDisposition(context.Background(), cfenforcement.Request{Extra: map[string]string{"ioc.nickname": "triage"}})
	if !errors.Is(err, cfenforcement.ErrUnregisteredExtraKey) {
		t.Fatalf("err=%v, want ErrUnregisteredExtraKey", err)
	}
	if rpc.got != nil {
		t.Fatal("submit reached CF despite an unregistered key")
	}
}

func TestIsRegisteredKey(t *testing.T) {
	for _, key := range []string{cfenforcement.KeyTransport, cfenforcement.KeyItemKind, cfenforcement.KeyAdapter, cfenforcement.KeyObserveMessageID, cfenforcement.KeyObserveForkID, cfenforcement.KeyObserveSessionID, cfenforcement.KeyObserveEventID, cfenforcement.KeyL9EpisodeURN} {
		if !cfenforcement.IsRegisteredKey(key) {
			t.Fatalf("%q should be registered", key)
		}
	}
	for _, key := range []string{"", "transport", "ioc.transport.extra", "ioc.transport "} {
		if cfenforcement.IsRegisteredKey(key) {
			t.Fatalf("%q should not be registered", key)
		}
	}
}

func TestInvalidExtraNeverReachesCF(t *testing.T) {
	valid := func() map[string]string {
		return map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}
	}
	cases := []map[string]string{nil, {}, {cfenforcement.KeyTransport: ""}, {cfenforcement.KeyTransport: "grpc"}, {cfenforcement.KeyTransport: cfenforcement.TransportHTTP, cfenforcement.KeyItemKind: "http"}, {cfenforcement.KeyTransport: cfenforcement.TransportHTTP, cfenforcement.KeyL9EpisodeURN: "https://example.com"}}
	cases = append(cases,
		map[string]string{cfenforcement.KeyTransport: "slim"},
		map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP, cfenforcement.KeyAdapter: "shadi_verifier"},
		map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP, cfenforcement.KeyAdapter: "unknown"},
	)
	for _, value := range []string{"", "urn:l9:", "urn:other:value", "urn:l9:a b", "urn:l9:episode:abc#fragment"} {
		extra := valid()
		extra[cfenforcement.KeyL9EpisodeURN] = value
		cases = append(cases, extra)
	}
	for i, extra := range cases {
		rpc := &fakeRPC{}
		if _, err := cfenforcement.NewForClient(rpc, 0).GetDisposition(context.Background(), cfenforcement.Request{Extra: extra}); !errors.Is(err, cfenforcement.ErrInvalidExtra) {
			t.Fatalf("case %d: %v", i, err)
		}
		if rpc.got != nil {
			t.Fatalf("case %d reached CF", i)
		}
	}
}

func TestRetiredAddressingKeysNeverReachCF(t *testing.T) {
	for _, key := range []string{"ioc.slim.source", "ioc.slim.destination", "ioc.slim.session_id", "ioc.slim.channel"} {
		rpc := &fakeRPC{}
		_, err := cfenforcement.NewForClient(rpc, 0).GetDisposition(context.Background(), cfenforcement.Request{Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP, key: "org/ns/value"}})
		if !errors.Is(err, cfenforcement.ErrUnregisteredExtraKey) || rpc.got != nil {
			t.Fatalf("retired key %q accepted: %v", key, err)
		}
	}
}
