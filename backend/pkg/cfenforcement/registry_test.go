// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement

import (
	"context"
	"errors"
	"strings"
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

func TestObserveCorrelationKeysAreRegisteredAndValidated(t *testing.T) {
	for _, key := range []string{KeyObserveMessageID, KeyObserveForkID, KeyObserveSessionID, KeyObserveEventID} {
		if !IsRegisteredKey(key) {
			t.Fatalf("%s not registered", key)
		}
		for _, transport := range []string{TransportHTTP, TransportSLIM} {
			extra := map[string]string{KeyTransport: transport, key: "msg-1"}
			if transport == TransportSLIM {
				extra[KeySLIMSource], extra[KeySLIMDestination], extra[KeySLIMSessionID] = "a/b/c", "d/e/f", "s"
			}
			if _, err := validateExtra(extra); err != nil {
				t.Fatalf("%s on %s: %v", key, transport, err)
			}
		}
		for name, value := range map[string]string{"empty": "", "control": "a\tb", "oversized": strings.Repeat("x", MaxCorrelationIDLen+1), "invalid utf8": "\xff"} {
			if _, err := validateExtra(map[string]string{KeyTransport: TransportHTTP, key: value}); !errors.Is(err, ErrInvalidExtra) {
				t.Fatalf("%s %s: err=%v", key, name, err)
			}
		}
		if _, err := validateExtra(map[string]string{KeyTransport: TransportHTTP, key: strings.Repeat("x", MaxCorrelationIDLen)}); err != nil {
			t.Fatalf("%s at the limit: %v", key, err)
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

func TestInvalidExtraNeverReachesCF(t *testing.T) {
	valid := func() map[string]string {
		return map[string]string{KeyTransport: TransportSLIM, KeySLIMSource: "org/ns/source", KeySLIMDestination: "org/ns/target", KeySLIMSessionID: "session"}
	}
	cases := []map[string]string{nil, {}, {KeyTransport: ""}, {KeyTransport: "grpc"}, {KeyTransport: TransportHTTP, KeyItemKind: "http"}, {KeyTransport: TransportHTTP, KeyL9EpisodeURN: "https://example.com"}}
	for _, key := range []string{KeySLIMSource, KeySLIMDestination, KeySLIMSessionID} {
		missing := valid()
		delete(missing, key)
		cases = append(cases, missing)
		empty := valid()
		empty[key] = " "
		cases = append(cases, empty)
	}
	for _, name := range []string{"target", "org//target", "org/ns/*", "org/ns/a b", "org/ns/target/extra"} {
		extra := valid()
		extra[KeySLIMDestination] = name
		cases = append(cases, extra)
	}
	for _, key := range []string{KeySLIMSource, KeySLIMDestination, KeySLIMSessionID, KeySLIMChannel} {
		extra := map[string]string{KeyTransport: TransportHTTP, key: "org/ns/value"}
		cases = append(cases, extra)
	}
	for _, value := range []string{"", "urn:l9:", "urn:other:value", "urn:l9:a b", "urn:l9:episode:abc#fragment"} {
		extra := valid()
		extra[KeyL9EpisodeURN] = value
		cases = append(cases, extra)
	}
	for i, extra := range cases {
		rpc := &fakeRPC{}
		if _, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{Extra: extra}); !errors.Is(err, ErrInvalidExtra) {
			t.Fatalf("case %d: %v", i, err)
		}
		if rpc.got != nil {
			t.Fatalf("case %d reached CF", i)
		}
	}
}

func TestRetryingClientValidatesBeforeDial(t *testing.T) {
	c := &retryingClient{dial: func(context.Context, Config) (Client, error) {
		t.Fatal("invalid metadata caused a dial")
		return nil, nil
	}}
	if _, err := c.GetDisposition(context.Background(), Request{}); !errors.Is(err, ErrInvalidExtra) {
		t.Fatalf("error=%v", err)
	}
}

func TestOptionalRegisteredValues(t *testing.T) {
	for _, kind := range []string{ItemKindL9Message, ItemKindToolCall} {
		rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}}
		extra := map[string]string{KeyTransport: TransportHTTP, KeyItemKind: kind}
		if _, err := NewForClient(rpc, 0).GetDisposition(context.Background(), Request{Extra: extra}); err != nil {
			t.Fatal(err)
		}
	}
	for _, channel := range []string{"org/ns/channel", "invalid"} {
		extra := map[string]string{KeyTransport: TransportSLIM, KeySLIMSource: "org/ns/source", KeySLIMDestination: "org/ns/target", KeySLIMSessionID: "s", KeySLIMChannel: channel}
		_, err := validateExtra(extra)
		if (err == nil) != (channel == "org/ns/channel") {
			t.Fatalf("channel %q: %v", channel, err)
		}
	}
}

func TestHostedVerifierMayOmitSessionButDoesNotRelaxRelay(t *testing.T) {
	extra := map[string]string{KeyTransport: TransportSLIM, KeyAdapter: AdapterSHADIVerifier, KeySLIMSource: "org/ns/source", KeySLIMDestination: "org/ns/target"}
	if _, err := validateExtra(extra); err != nil {
		t.Fatal(err)
	}
	delete(extra, KeyAdapter)
	if _, err := validateExtra(extra); err == nil {
		t.Fatal("relay without session accepted")
	}
	extra[KeyAdapter] = "arbitrary"
	if _, err := validateExtra(extra); err == nil {
		t.Fatal("unknown adapter accepted")
	}
	extra = map[string]string{KeyTransport: TransportHTTP, KeyAdapter: AdapterSHADIVerifier}
	if _, err := validateExtra(extra); err == nil {
		t.Fatal("hosted profile on HTTP accepted")
	}
}

func TestOpenShellAdapterIsHTTPOnly(t *testing.T) {
	if _, err := validateExtra(map[string]string{KeyTransport: TransportHTTP, KeyAdapter: AdapterOpenShellMiddleware}); err != nil {
		t.Fatal(err)
	}
	if _, err := validateExtra(map[string]string{KeyTransport: TransportSLIM, KeyAdapter: AdapterOpenShellMiddleware, KeySLIMSource: "org/ns/a", KeySLIMDestination: "org/ns/b", KeySLIMSessionID: "session"}); err == nil {
		t.Fatal("OpenShell cannot claim SLIM mediation")
	}
}
