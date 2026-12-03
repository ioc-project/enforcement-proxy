// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"context"
	"errors"
	cfenforcement "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"strings"
	"testing"

	cfpb "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
)

func TestObserveCorrelationKeysAreRegisteredAndValidated(t *testing.T) {
	for _, key := range []string{cfenforcement.KeyObserveMessageID, cfenforcement.KeyObserveForkID, cfenforcement.KeyObserveSessionID, cfenforcement.KeyObserveEventID} {
		if !cfenforcement.IsRegisteredKey(key) {
			t.Fatalf("%s not registered", key)
		}
		for _, transport := range []string{cfenforcement.TransportHTTP, cfenforcement.TransportSLIM} {
			extra := map[string]string{cfenforcement.KeyTransport: transport, key: "msg-1"}
			if transport == cfenforcement.TransportSLIM {
				extra[cfenforcement.KeySLIMSource], extra[cfenforcement.KeySLIMDestination], extra[cfenforcement.KeySLIMSessionID] = "a/b/c", "d/e/f", "s"
			}
			if _, err := cfenforcement.ValidateExtra(extra); err != nil {
				t.Fatalf("%s on %s: %v", key, transport, err)
			}
		}
		for name, value := range map[string]string{"empty": "", "control": "a\tb", "oversized": strings.Repeat("x", cfenforcement.MaxCorrelationIDLen+1), "invalid utf8": "\xff"} {
			if _, err := cfenforcement.ValidateExtra(map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP, key: value}); !errors.Is(err, cfenforcement.ErrInvalidExtra) {
				t.Fatalf("%s %s: err=%v", key, name, err)
			}
		}
		if _, err := cfenforcement.ValidateExtra(map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP, key: strings.Repeat("x", cfenforcement.MaxCorrelationIDLen)}); err != nil {
			t.Fatalf("%s at the limit: %v", key, err)
		}
	}
}

func TestRetryingClientValidatesBeforeDial(t *testing.T) {
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{}, func(context.Context, cfenforcement.Config) (cfenforcement.Client, error) {
		t.Fatal("invalid metadata caused a dial")
		return nil, nil
	})
	if _, err := c.GetDisposition(context.Background(), cfenforcement.Request{}); !errors.Is(err, cfenforcement.ErrInvalidExtra) {
		t.Fatalf("error=%v", err)
	}
}

func TestOptionalRegisteredValues(t *testing.T) {
	for _, kind := range []string{cfenforcement.ItemKindL9Message, cfenforcement.ItemKindToolCall} {
		rpc := &fakeRPC{response: &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}}
		extra := map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP, cfenforcement.KeyItemKind: kind}
		if _, err := cfenforcement.NewForClient(rpc, 0).GetDisposition(context.Background(), cfenforcement.Request{Extra: extra}); err != nil {
			t.Fatal(err)
		}
	}
	for _, channel := range []string{"org/ns/channel", "invalid"} {
		extra := map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportSLIM, cfenforcement.KeySLIMSource: "org/ns/source", cfenforcement.KeySLIMDestination: "org/ns/target", cfenforcement.KeySLIMSessionID: "s", cfenforcement.KeySLIMChannel: channel}
		_, err := cfenforcement.ValidateExtra(extra)
		if (err == nil) != (channel == "org/ns/channel") {
			t.Fatalf("channel %q: %v", channel, err)
		}
	}
}

func TestHostedVerifierMayOmitSessionButDoesNotRelaxRelay(t *testing.T) {
	extra := map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportSLIM, cfenforcement.KeyAdapter: cfenforcement.AdapterSHADIVerifier, cfenforcement.KeySLIMSource: "org/ns/source", cfenforcement.KeySLIMDestination: "org/ns/target"}
	if _, err := cfenforcement.ValidateExtra(extra); err != nil {
		t.Fatal(err)
	}
	delete(extra, cfenforcement.KeyAdapter)
	if _, err := cfenforcement.ValidateExtra(extra); err == nil {
		t.Fatal("relay without session accepted")
	}
	extra[cfenforcement.KeyAdapter] = "arbitrary"
	if _, err := cfenforcement.ValidateExtra(extra); err == nil {
		t.Fatal("unknown adapter accepted")
	}
	extra = map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP, cfenforcement.KeyAdapter: cfenforcement.AdapterSHADIVerifier}
	if _, err := cfenforcement.ValidateExtra(extra); err == nil {
		t.Fatal("hosted profile on HTTP accepted")
	}
}

func TestOpenShellAdapterIsHTTPOnly(t *testing.T) {
	if _, err := cfenforcement.ValidateExtra(map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP, cfenforcement.KeyAdapter: cfenforcement.AdapterOpenShellMiddleware}); err != nil {
		t.Fatal(err)
	}
	if _, err := cfenforcement.ValidateExtra(map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportSLIM, cfenforcement.KeyAdapter: cfenforcement.AdapterOpenShellMiddleware, cfenforcement.KeySLIMSource: "org/ns/a", cfenforcement.KeySLIMDestination: "org/ns/b", cfenforcement.KeySLIMSessionID: "session"}); err == nil {
		t.Fatal("OpenShell cannot claim SLIM mediation")
	}
}

func TestResponsePhaseRequiresCompleteSDKReferences(t *testing.T) {
	extra := map[string]string{cfenforcement.KeyTransport: "http", cfenforcement.KeyItemKind: "l9_message", cfenforcement.KeyEnforcementPhase: "a2a_response", cfenforcement.KeyObserveSessionID: "session", cfenforcement.KeyObserveEventID: "sent", cfenforcement.KeyObserveMessageID: "message"}
	if _, err := cfenforcement.ValidateExtra(extra); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{cfenforcement.KeyObserveSessionID, cfenforcement.KeyObserveEventID, cfenforcement.KeyObserveMessageID} {
		old := extra[key]
		delete(extra, key)
		if _, err := cfenforcement.ValidateExtra(extra); err == nil {
			t.Fatalf("missing %s accepted", key)
		}
		extra[key] = old
	}
	extra[cfenforcement.KeyEnforcementPhase] = "request"
	if _, err := cfenforcement.ValidateExtra(extra); err == nil {
		t.Fatal("unregistered phase accepted")
	}
}
