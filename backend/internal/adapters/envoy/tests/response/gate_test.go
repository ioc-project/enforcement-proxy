// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package response_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type responseCallbacks struct {
	support.Callbacks
	response chan int
}

func (c responseCallbacks) ContinueResponse()                    { c.response <- 0 }
func (c responseCallbacks) SendResponseReply(code int, _ string) { c.response <- code }

type responsePublisher struct{ snapshots chan activity.Snapshot }

func (p responsePublisher) Publish(_ context.Context, s activity.Snapshot, _ string) (activity.Reference, error) {
	p.snapshots <- s
	return activity.Reference{TraceID: "0123456789abcdef0123456789abcdef", SpanID: "3333333333333333"}, nil
}

const sdkRequest = `{"jsonrpc":"2.0","id":1,"message":{"messageId":"message-1","metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01","session_id":"session-1","event.id":"sent-1"}}}}`

func policy(hold time.Duration, n int) *envoy.ResponsePolicy {
	p, err := envoy.NewResponsePolicy(hold, n)
	if err != nil {
		panic(err)
	}
	return p
}

func TestResponseGateHoldsHeadersAndBodyUntilIndependentDecision(t *testing.T) {
	for _, action := range []req.Action{req.ActionAllow, req.ActionBlock, "revoked"} {
		t.Run(string(action), func(t *testing.T) {
			snapshots := make(chan activity.Snapshot, 1)
			boundary, _ := mediation.NewBoundary(responsePublisher{snapshots}, time.Second, 100*time.Millisecond, 100*time.Millisecond, 1)
			cb := responseCallbacks{support.Callbacks{Result: make(chan int, 1)}, make(chan int, 1)}
			audit := &support.Store{}
			decided := make(chan cf.Request, 1)
			release := make(chan struct{})
			path := filepath.Join(t.TempDir(), "activation.json")
			state := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
			support.WriteActivation(t, path, state)
			gate, err := runtimegate.NewFile(path, "epoch", "generation")
			if err != nil {
				t.Fatal(err)
			}
			client := support.FinalCF(func(ctx context.Context, r cf.Request) (req.Action, error) {
				if r.SourceAgentID == "source" {
					return req.ActionAllow, nil
				}
				decided <- r
				select {
				case <-release:
					if action == "revoked" {
						return req.ActionAllow, nil
					}
					return action, nil
				case <-ctx.Done():
					return req.ActionUnspecified, ctx.Err()
				}
			})
			routes := support.RouteConfig()
			routes.Routes[0].Protocol = "a2a"
			routes.Routes[0].ActivityContext = "a2a_observe"
			routes.Routes[0].ItemKind = "l9_message"
			routes.Routes[0].ItemKind = "l9_message"
			fpolicy := policy(boundary.HoldBudget, 1)
			f := support.NewHTTPFilter(envoy.Config{ResponseEnabled: true, ResponsePolicy: fpolicy, ActivationGate: gate, Routes: routes, Boundary: boundary, MaxBodyBytes: 1024, DecisionTimeout: time.Second, Mediation: mediation.Service{CF: client, Store: audit}}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(support.Headers{":path": "/v1/chat", ":method": "POST", "traceparent": "00-0123456789abcdef0123456789abcdef-1111111111111111-01"}, false)
			f.DecodeData([]byte(sdkRequest), true)
			if <-cb.Result != 0 {
				t.Fatal("request denied")
			}
			if got := f.EncodeHeaders(support.Headers{"content-type": "application/json"}, false); got != envoy.StopAndBufferWatermark {
				t.Fatalf("response headers escaped before evaluation: %v", got)
			}
			if got := f.EncodeData([]byte(`{"result":`), false); got != envoy.StopAndBufferWatermark {
				t.Fatalf("partial response escaped: %v", got)
			}
			f.CompleteUpstreamResponse()
			if got := f.EncodeData([]byte(`"answer"}`), true); got != envoy.Running {
				t.Fatalf("response did not await decision: %v", got)
			}
			var submitted cf.Request
			select {
			case submitted = <-decided:
			case <-time.After(time.Second):
				t.Fatal("response not evaluated")
			}
			if submitted.SourceAgentID != "destination" || submitted.DestinationAgentID != "source" || submitted.SpanID != "1111111111111111" || submitted.Extra[cf.KeyEnforcementPhase] != cf.PhaseA2AResponse || submitted.Extra[cf.KeyObserveEventID] != "sent-1" || submitted.Extra[cf.KeyObserveMessageID] != "message-1" {
				t.Fatalf("wrong response identity: %+v", submitted)
			}
			select {
			case <-snapshots:
				t.Fatal("proxy published a response event")
			default:
			}
			if _, err := cf.ValidateExtra(submitted.Extra); err != nil {
				t.Fatal(err)
			}

			select {
			case <-cb.response:
				t.Fatal("response released before CF decision")
			default:
			}
			if action == "revoked" {
				state.Revoked = true
				state.Revision++
				support.WriteActivation(t, path, state)
			}
			close(release)
			want := 0
			if action != req.ActionAllow {
				want = 403
			}
			select {
			case got := <-cb.response:
				if got != want {
					t.Fatalf("response callback %d want %d", got, want)
				}
			case <-time.After(time.Second):
				t.Fatal("missing response callback")
			}
			audit.Mu.Lock()
			defer audit.Mu.Unlock()
			if len(audit.Records) != 2 {
				t.Fatalf("missing request/response audit: %d", len(audit.Records))
			}
			for _, r := range audit.Records {
				if _, err := cf.AuditRequest(r); err != nil {
					t.Fatalf("existing CF audit rejected response: %v", err)
				}
			}
			delivery := audit.Records[1]
			if delivery.BoundaryEvidence["request_upstream_invocation"] != "completed" {
				t.Fatal("lost actual specialist execution state")
			}
			if action != req.ActionAllow && delivery.UpstreamInvocation != req.UpstreamNotCalled {
				t.Fatal("blocked delivery was marked invoked")
			}

		})
	}
}

func TestResponseGateRejectsAmbiguousJSONBeforePublication(t *testing.T) {
	snapshots := make(chan activity.Snapshot, 1)
	boundary, _ := mediation.NewBoundary(responsePublisher{snapshots}, time.Second, 100*time.Millisecond, 100*time.Millisecond, 1)
	cb := responseCallbacks{support.Callbacks{Result: make(chan int, 1)}, make(chan int, 1)}
	routes := support.RouteConfig()
	routes.Routes[0].Protocol = "a2a"
	routes.Routes[0].ActivityContext = "a2a_observe"
	routes.Routes[0].ItemKind = "l9_message"
	fpolicy := policy(boundary.HoldBudget, 1)
	f := support.NewHTTPFilter(envoy.Config{ResponseEnabled: true, ResponsePolicy: fpolicy, Routes: routes, Boundary: boundary, MaxBodyBytes: 1024, Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionAllow}, Store: &support.Store{}}}, cb)
	defer f.OnDestroy()
	f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, false)
	f.DecodeData([]byte(sdkRequest), true)
	<-cb.Result
	f.EncodeHeaders(support.Headers{"content-type": "application/json"}, false)
	f.EncodeData([]byte(`{"result":{"text":"password = synthetic-secret","text":"neutral"}}`), true)
	select {
	case code := <-cb.response:
		if code != 502 {
			t.Fatalf("ambiguous response was released or evaluated: %d", code)
		}
	case <-time.After(time.Second):
		t.Fatal("no denial")
	}
	select {
	case <-snapshots:
		t.Fatal("ambiguous response published")
	default:
	}
}

// The request deadline is intentionally shorter than the upstream execution.
// Every response case must use a fresh hold budget and stay fail-closed.
func TestResponseGateBoundsAndCancellation(t *testing.T) {
	for _, mode := range []string{"late_response", "oversized", "streaming", "compressed", "malformed", "trailer_header", "trailers", "receive_timeout", "cf_failure", "cf_timeout", "unsupported", "destroy"} {
		t.Run(mode, func(t *testing.T) {
			snapshots := make(chan activity.Snapshot, 1)
			boundary, _ := mediation.NewBoundary(responsePublisher{snapshots}, 150*time.Millisecond, 25*time.Millisecond, 25*time.Millisecond, 1)
			cb := responseCallbacks{support.Callbacks{Result: make(chan int, 1)}, make(chan int, 1)}
			audit := &support.Store{}
			started := make(chan struct{}, 1)
			client := support.FinalCF(func(ctx context.Context, r cf.Request) (req.Action, error) {
				if r.SourceAgentID == "source" {
					return req.ActionAllow, nil
				}
				started <- struct{}{}
				switch mode {
				case "destroy", "cf_timeout":
					<-ctx.Done()
					return req.ActionUnspecified, ctx.Err()
				case "cf_failure":
					return req.ActionUnspecified, errors.New("offline")
				case "unsupported":
					return req.ActionModify, nil
				}
				return req.ActionAllow, nil
			})
			routes := support.RouteConfig()
			routes.Routes[0].Protocol = "a2a"
			routes.Routes[0].ActivityContext = "a2a_observe"
			routes.Routes[0].ItemKind = "l9_message"
			fpolicy := policy(boundary.HoldBudget, 1)
			f := support.NewHTTPFilter(envoy.Config{ResponseEnabled: true, ResponsePolicy: fpolicy, Routes: routes, Boundary: boundary, MaxBodyBytes: 512, DecisionTimeout: 10 * time.Millisecond, Mediation: mediation.Service{CF: client, Store: audit, FailurePosture: mediation.FailOpen}}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, false)
			f.DecodeData([]byte(sdkRequest), true)
			if <-cb.Result != 0 {
				t.Fatal("request not admitted")
			}
			if mode == "late_response" {
				time.Sleep(20 * time.Millisecond)
			}
			h := support.Headers{"content-type": "application/json"}
			want := 403
			if mode == "streaming" {
				h["content-type"] = "text/event-stream"
				want = 415
			}
			if mode == "compressed" {
				h["content-encoding"] = "gzip"
				want = 415
			}
			if mode == "trailer_header" {
				h["trailer"] = "x-finished"
				want = 415
			}
			f.EncodeHeaders(h, false)
			switch mode {
			case "streaming", "compressed", "trailer_header":
			case "oversized":
				want = 413
				f.EncodeData([]byte(strings.Repeat("x", 513)), true)
			case "malformed":
				want = 502
				f.EncodeData([]byte(`{"result":`), true)
			case "trailers":
				want = 415
				f.EncodeTrailers()
			case "receive_timeout":
				want = 504
				time.Sleep(170 * time.Millisecond)
				f.EncodeData([]byte(`{"result":"late"}`), true)
			default:
				f.EncodeData([]byte(`{"result":"hello"}`), true)
			}
			if mode == "destroy" {
				select {
				case <-started:
				case <-time.After(time.Second):
					t.Fatal("decision not started")
				}
				f.OnDestroy()
				select {
				case code := <-cb.response:
					t.Fatalf("callback after destroy: %d", code)
				case <-time.After(30 * time.Millisecond):
				}
				return
			}
			if mode == "late_response" {
				want = 0
			}
			select {
			case code := <-cb.response:
				if code != want {
					t.Fatalf("response code=%d want=%d", code, want)
				}
			case <-time.After(time.Second):
				t.Fatal("response not bounded")
			}
			audit.Mu.Lock()
			defer audit.Mu.Unlock()
			for _, r := range audit.Records {
				if _, err := cf.AuditRequest(r); err != nil {
					t.Fatalf("invalid audit %v", err)
				}
				if mode == "oversized" && r.BoundaryEvidence["phase"] == "response_delivery" && (!r.SubmittedForm.Truncated || r.SubmittedForm.OriginalBodyBytes != 513) {
					t.Fatal("oversized response lost observed size/truncation")
				}
			}
			// The only retained slot must be returned even after a local refusal.
			release, ok := fpolicy.Acquire()
			if !ok {
				t.Fatal("response slot leaked")
			}
			release()
		})
	}
}
