// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package response_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/auditpipeline"
)

func TestStreamCompletionCancelsMediationWithoutCallingEnvoyAndRecordsFinalOutcome(t *testing.T) {
	started := make(chan struct{}, 1)
	cb := support.Callbacks{Result: make(chan int, 1)}
	audit := &support.Store{}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.BlockingCFClient{Started: started}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true); got != envoy.Running {
		t.Fatalf("status=%v", got)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("mediation did not start")
	}
	f.OnStreamComplete()
	select {
	case result := <-cb.Result:
		t.Fatalf("callback=%d after stream completion", result)
	case <-time.After(100 * time.Millisecond):
	}
	audit.Mu.Lock()
	defer audit.Mu.Unlock()
	if len(audit.Records) != 1 || audit.Records[0].AppliedOutcome != req.OutcomeDegraded {
		t.Fatalf("records=%#v, want one degraded final record", audit.Records)
	}
}

func TestResponseBodyMarksAllowedAuditCompleted(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	audit := &support.Store{}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true); got != envoy.Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.Result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
	if got := f.EncodeHeaders(nil, false); got != envoy.Continue {
		t.Fatalf("status=%v", got)
	}
	if got := f.EncodeData(nil, true); got != envoy.Continue {
		t.Fatalf("status=%v", got)
	}
	f.CompleteUpstreamResponse()
	audit.Mu.Lock()
	defer audit.Mu.Unlock()
	if audit.Records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("record=%#v", audit.Records[0])
	}
}

func TestResponseTrailersMarkAllowedAuditCompleted(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	audit := &support.Store{}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true) != envoy.Running || <-cb.Result != 0 {
		t.Fatal("allow mediation did not continue")
	}
	f.EncodeHeaders(nil, false)
	f.EncodeTrailers()
	f.CompleteUpstreamResponse()
	audit.Mu.Lock()
	defer audit.Mu.Unlock()
	if len(audit.Records) != 1 || audit.Records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v", audit.Records)
	}
}

func TestLocalResponseAfterAllowKeepsAuditAttempted(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	audit := &support.Store{}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true) != envoy.Running || <-cb.Result != 0 {
		t.Fatal("allow mediation did not continue")
	}
	// Envoy encodes router-generated errors through this callback too. The
	// transport-neutral filter must not treat that as an upstream response.
	f.EncodeHeaders(nil, true)
	f.OnStreamComplete()
	audit.Mu.Lock()
	defer audit.Mu.Unlock()
	if len(audit.Records) != 1 || audit.Records[0].UpstreamInvocation != req.UpstreamAttempted {
		t.Fatalf("records=%#v", audit.Records)
	}
}

func TestAbortedUpstreamRecordsAllowedAttempt(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	audit := &support.Store{}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true) != envoy.Running || <-cb.Result != 0 {
		t.Fatal("allow mediation did not continue")
	}
	// No response callback means Envoy did not observe a completed upstream
	// response (for example, a reset after forwarding the request).
	f.OnStreamComplete()
	audit.Mu.Lock()
	defer audit.Mu.Unlock()
	if len(audit.Records) != 1 || audit.Records[0].AppliedOutcome != req.OutcomeAllowed || audit.Records[0].UpstreamInvocation != req.UpstreamAttempted {
		t.Fatalf("records=%#v", audit.Records)
	}
}

func TestEnvoyFinalEvidenceThroughController(t *testing.T) {
	for _, mode := range []string{"allow", "block", "fail_open", "fail_closed", "peer_changed", "destroy_allow", "destroy_fail_open"} {
		t.Run(mode, func(t *testing.T) {
			pipeline := auditpipeline.New(t)
			cb := support.Callbacks{Result: make(chan int, 2)}
			var callbacksImpl envoy.Callbacks = cb
			if mode == "peer_changed" {
				callbacksImpl = &support.ChangingPeerCallbacks{Callbacks: cb}
			}
			action := req.ActionAllow
			outcome := req.OutcomeAllowed
			upstream := req.UpstreamCompleted
			posture := mediation.FailClosed
			if mode == "block" {
				action = req.ActionBlock
				outcome = req.OutcomeBlocked
				upstream = req.UpstreamNotCalled
			}
			if mode == "fail_open" || mode == "fail_closed" || mode == "destroy_fail_open" {
				action = req.ActionUnspecified
				outcome = req.OutcomeDegraded
				posture = mediation.FailOpen
			}
			if mode == "fail_closed" {
				posture = mediation.FailClosed
				upstream = req.UpstreamNotCalled
			}
			if mode == "peer_changed" || mode == "destroy_allow" || mode == "destroy_fail_open" {
				outcome = req.OutcomeDegraded
				upstream = req.UpstreamNotCalled
			}
			var f *envoy.HTTPFilter
			client := support.FinalCF(func(context.Context, cf.Request) (req.Action, error) {
				if mode == "destroy_allow" || mode == "destroy_fail_open" {
					f.OnDestroy()
				}
				if action == req.ActionUnspecified {
					return action, status.Error(codes.Unavailable, "CF offline")
				}
				return action, nil
			})
			f = support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: pipeline.Delivery, FailurePosture: posture}}, callbacksImpl)
			f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true)
			if mode != "destroy_allow" && mode != "destroy_fail_open" {
				select {
				case code := <-cb.Result:
					if upstream == req.UpstreamCompleted {
						if code != 0 {
							t.Fatalf("reply=%d", code)
						}
						f.CompleteUpstreamResponse()
					} else if code != 403 {
						t.Fatalf("denied request continued: reply=%d", code)
					}
				case <-time.After(time.Second):
					t.Fatal("no transport callback")
				}
				f.OnStreamComplete()
			}
			r := pipeline.Record(t)
			if r.ReturnedDisposition != action || r.AppliedOutcome != outcome || r.UpstreamInvocation != upstream {
				t.Fatalf("record=%+v", r)
			}
			if (mode == "destroy_allow" || mode == "destroy_fail_open") && r.DegradationReason != "canceled_before_upstream" {
				t.Fatalf("reason=%s", r.DegradationReason)
			}
			if mode == "peer_changed" && r.DegradationReason != "local_validation" {
				t.Fatalf("reason=%s", r.DegradationReason)
			}
			f.OnDestroy()
			select {
			case code := <-cb.Result:
				t.Fatalf("unexpected extra/teardown callback: %d", code)
			default:
			}
		})
	}
}
