// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type lateDisposition struct{ Started, release chan struct{} }

func (c lateDisposition) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	close(c.Started)
	<-c.release
	return req.ActionBlock, nil
}

func (lateDisposition) Close() error { return nil }

func TestReleaseRejectionLogsOnlyValidationResults(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	path := filepath.Join(t.TempDir(), "private-controller-state.json")
	state := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
	support.WriteActivation(t, path, state)
	gate, err := runtimegate.NewFile(path, state.Epoch, state.Generation)
	if err != nil {
		t.Fatal(err)
	}
	client := support.FinalCF(func(context.Context, cf.Request) (req.Action, error) {
		state.Revision++
		state.Revoked = true
		support.WriteActivation(t, path, state)
		return req.ActionAllow, nil
	})
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := envoy.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), ActivationGate: gate, Mediation: mediation.Service{CF: client, Store: &support.Store{}}}, cb)
	f.DecodeHeaders(support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, true)
	if code := support.AwaitActivationReply(t, cb.Result); code != 403 {
		t.Fatalf("revoked allow returned %d", code)
	}
	f.OnDestroy()
	if strings.Contains(output.String(), path) {
		t.Fatal("private control path leaked")
	}
	decoder := json.NewDecoder(&output)
	for decoder.More() {
		var event map[string]any
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event["stage"] == "enforcement.release_rejected" {
			if event["peer_binding_valid"] != true || event["activation_valid"] != false || event["decision_context_valid"] != true || event["trace_id"] != "0123456789abcdef0123456789abcdef" || event["span_id"] != "2222222222222222" {
				t.Fatalf("release diagnostics are incomplete: %v", event)
			}
			return
		}
	}
	t.Fatal("missing release rejection diagnostics")
}

func TestLogsDecisionApplicationWithoutExposingBodyOrCredentials(t *testing.T) {
	for _, tc := range []struct {
		name               string
		client             support.CFClient
		posture            mediation.FailurePosture
		code               int
		operation, outcome string
	}{
		{"allow", support.CFClient{Action: req.ActionAllow}, mediation.FailClosed, 0, "continue", "allowed"},
		{"block", support.CFClient{Action: req.ActionBlock}, mediation.FailClosed, 403, "local_reply", "blocked"},
		{"fail_open", support.CFClient{Err: status.Error(codes.Unavailable, "offline")}, mediation.FailOpen, 0, "continue", "degraded"},
		{"fail_closed", support.CFClient{Err: status.Error(codes.Unavailable, "offline")}, mediation.FailClosed, 403, "local_reply", "degraded"},
		{"unsupported", support.CFClient{Action: req.ActionModify}, mediation.FailClosed, 502, "local_reply", "unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
			defer slog.SetDefault(previous)
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: tc.client, Store: &support.Store{}, FailurePosture: tc.posture}, MaxBodyBytes: 100}, cb)
			f.DecodeHeaders(support.Headers{":path": "/v1/chat?secret=query-secret", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01", "authorization": "Bearer credential-secret", "cookie": "cookie-secret", "content-type": "application/json"}, false)
			f.DecodeData([]byte(`{"message":"body-secret"}`), true)
			select {
			case code := <-cb.Result:
				if code != tc.code {
					t.Fatalf("reply=%d", code)
				}
			case <-time.After(time.Second):
				t.Fatal("no callback")
			}
			f.OnDestroy() // Joins the terminal callback and its log before reading the buffer.
			for _, secret := range []string{"query-secret", "credential-secret", "cookie-secret", "body-secret"} {
				if strings.Contains(output.String(), secret) {
					t.Fatalf("leaked %s", secret)
				}
			}
			var applied map[string]any
			stages := map[string]bool{}
			decoder := json.NewDecoder(&output)
			for decoder.More() {
				var event map[string]any
				if err := decoder.Decode(&event); err != nil {
					t.Fatal(err)
				}
				stage, _ := event["stage"].(string)
				stages[stage] = true
				if stage == "enforcement.applied" {
					applied = event
				}
			}
			if !stages["headers.received"] || !stages["context.resolved"] || applied == nil {
				t.Fatalf("missing lifecycle events: %v", stages)
			}
			if applied["operation"] != tc.operation || applied["applied_outcome"] != tc.outcome || applied["span_id"] != "2222222222222222" || applied["source_agent_id"] != "source" {
				t.Fatalf("application log: %v", applied)
			}
			if tc.code != 0 && applied["http_status"] != float64(tc.code) {
				t.Fatalf("status: %v", applied)
			}
		})
	}
}

func TestLateBlockLogsCancellationWithoutClaimingApplication(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	client := lateDisposition{Started: make(chan struct{}), release: make(chan struct{})}
	events := make(chan string, 1)
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: support.OrderedStore{Events: events}}}, cb)
	f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true)
	select {
	case <-client.Started:
	case <-time.After(time.Second):
		t.Fatal("CF not reached")
	}
	f.OnDestroy()
	close(client.release)
	select {
	case <-events:
	case <-time.After(time.Second):
		t.Fatal("no cancellation record")
	}
	if len(cb.Result) != 0 {
		t.Fatal("callback ran after teardown")
	}
	if !strings.Contains(output.String(), `"stage":"enforcement.canceled"`) || strings.Contains(output.String(), `"stage":"enforcement.applied"`) || strings.Contains(output.String(), `"outcome":"DENY"`) {
		t.Fatalf("late block logged as applied: %s", output.String())
	}
}

func TestInitialActivationRejectionLogsSafeStageWithoutCF(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	cb := support.Callbacks{Result: make(chan int, 1)}
	client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
	f := envoy.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: &support.Store{}}}, cb)
	f.DecodeHeaders(support.Headers{":path": "/v1/chat", "authorization": "Bearer private-token"}, true)
	if code := support.AwaitActivationReply(t, cb.Result); code != 403 {
		t.Fatalf("missing activation returned %d", code)
	}
	f.OnDestroy()
	if len(client.Requests) != 0 {
		t.Fatal("initial activation rejection called CF")
	}
	if strings.Contains(output.String(), "private-token") {
		t.Fatal("credential leaked")
	}
	decoder := json.NewDecoder(&output)
	for decoder.More() {
		var event map[string]any
		if decoder.Decode(&event) != nil {
			t.Fatal("invalid log")
		}
		if event["stage"] == "enforcement.validation_rejected" {
			if event["cause"] != "activation" {
				t.Fatalf("wrong rejection stage: %v", event)
			}
			return
		}
	}
	t.Fatal("initial activation failure is silent")
}
