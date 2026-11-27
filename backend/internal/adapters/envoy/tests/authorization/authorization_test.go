// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package authorization_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestHTTPForwardsIncomingTraceAndSpan(t *testing.T) {
	for _, version := range []string{"00", "01"} {
		t.Run(version, func(t *testing.T) {
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 100}, cb)
			defer f.OnDestroy()
			parent := version + "-0123456789abcdef0123456789abcdef-2222222222222222-01"
			h := support.Headers{":path": "/v1/chat", "content-type": "application/json", "traceparent": parent}
			if got := f.DecodeHeaders(h, true); got != envoy.Running {
				t.Fatalf("status=%v", got)
			}
			if status := <-cb.Result; status != 0 {
				t.Fatalf("reply=%d", status)
			}
			r := <-client.Requests
			if r.TraceID != "0123456789abcdef0123456789abcdef" || r.SpanID != "2222222222222222" || h["traceparent"] != parent {
				t.Fatalf("reference changed: %+v headers=%v", r, h)
			}
		})
	}
}

func TestMalformedHTTPReferenceCannotFailOpen(t *testing.T) {
	client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: mediation.FailOpen}}, cb)
	defer f.OnDestroy()
	h := support.Headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-0000000000000000-01"}
	f.DecodeHeaders(h, true)
	if <-cb.Result != 403 || len(client.Requests) != 0 || h["traceparent"] != "00-0123456789abcdef0123456789abcdef-0000000000000000-01" {
		t.Fatalf("invalid reference admitted or replaced: %v", h)
	}
}

func TestRouteClassificationAndSubjectsIgnoreCallerHeaders(t *testing.T) {
	for _, kind := range []string{cf.ItemKindToolCall, cf.ItemKindL9Message} {
		client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
		routes := support.RouteConfig()
		routes.Routes[0].ItemKind = kind
		cb := support.Callbacks{Result: make(chan int, 1)}
		f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}}, MaxBodyBytes: 100}, cb)
		defer f.OnDestroy()
		h := support.Headers{":path": "/v1/chat?source_agent_id=attacker", ":authority": "attacker", "source_agent_id": "attacker", "destination_agent_id": "attacker", "ioc.item.kind": "spoofed", "ioc.transport": "slim"}
		if f.DecodeHeaders(h, true) != envoy.Running {
			t.Fatal("mediation did not start")
		}
		if <-cb.Result != 0 {
			t.Fatal("unexpected denial")
		}
		r := <-client.Requests
		if r.SourceAgentID != "source" || r.DestinationAgentID != "destination" || r.Extra[cf.KeyItemKind] != kind || r.Extra[cf.KeyTransport] != cf.TransportHTTP {
			t.Fatalf("caller changed configured subject or classification: %+v", r)
		}
	}
}

func TestUnconfiguredRouteBypassesMediation(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionAllow}, Store: &support.Store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/health"}, true); got != envoy.Continue {
		t.Fatalf("status=%v", got)
	}
	select {
	case value := <-cb.Result:
		t.Fatalf("callback=%d", value)
	default:
	}
}

func TestEmptyRouteDirectionsLeaveCallerHTTPUnmediated(t *testing.T) {
	for _, direction := range []string{"inbound", "outbound"} {
		t.Run(direction, func(t *testing.T) {
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			audit := &support.Store{}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: envoy.RouteTable{Direction: direction, Routes: []envoy.Route{}}, Mediation: mediation.Service{CF: client, Store: audit}, MaxBodyBytes: 100}, cb)
			defer f.OnDestroy()
			h := support.Headers{":path": "/ask", ":method": "POST", "content-type": "application/json"}
			if f.DecodeHeaders(h, false) != envoy.Continue || f.DecodeData([]byte(`{"question":"trip"}`), true) != envoy.Continue {
				t.Fatal("empty route direction intercepted caller HTTP")
			}
			if len(client.Requests) != 0 || len(cb.Result) != 0 || len(audit.Records) != 0 {
				t.Fatal("empty route direction emitted mediation or audit")
			}
		})
	}
}

func TestConfiguredBlockRecordsOnlyAfterLocalReply(t *testing.T) {
	events := make(chan string, 2)
	cb := support.OrderedCallbacks{Result: make(chan int, 1), Events: events}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionBlock}, Store: support.OrderedStore{Events: events}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true); got != envoy.Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.Result; got != 403 {
		t.Fatalf("reply=%d", got)
	}
	if first := <-events; first != "reply" {
		t.Fatalf("first event=%q, want local reply", first)
	}
	select {
	case event := <-events:
		t.Fatalf("event=%q before stream completion, want no audit record", event)
	default:
	}
	f.OnStreamComplete()
	if second := <-events; second != "record" {
		t.Fatalf("second event=%q, want audit record after local reply", second)
	}
}

func TestConfiguredCFErrorFailsClosedWithAudited403(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	audit := &support.Store{}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Err: errors.New("unavailable")}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true); got != envoy.Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.Result; got != 403 {
		t.Fatalf("reply=%d", got)
	}
	f.OnStreamComplete()
	audit.Mu.Lock()
	defer audit.Mu.Unlock()
	if len(audit.Records) != 1 || audit.Records[0].AppliedOutcome != req.OutcomeDegraded || audit.Records[0].DegradationReason != "posture=fail_closed trigger=cf_error" {
		t.Fatalf("records=%#v", audit.Records)
	}
}

func TestConfiguredCFErrorFailsOpenWhenExplicitlyConfigured(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	audit := &support.Store{}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Err: status.Error(codes.Unavailable, "unavailable")}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true); got != envoy.Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.Result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
	f.EncodeHeaders(nil, true)
	f.CompleteUpstreamResponse()
	audit.Mu.Lock()
	defer audit.Mu.Unlock()
	if len(audit.Records) != 1 || audit.Records[0].AppliedOutcome != req.OutcomeDegraded || audit.Records[0].DegradationReason != "posture=fail_open trigger=cf_unreachable" || audit.Records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v", audit.Records)
	}
}

func TestConfiguredDeferredActionReplies502(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionInject}, Store: &support.Store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true); got != envoy.Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.Result; got != 502 {
		t.Fatalf("reply=%d", got)
	}
}

func TestConfiguredBodyAboveLimitIsTruncatedButStillMediatedAndAudited(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	audit := &support.Store{}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionBlock}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 3}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, false); got != envoy.StopAndBufferWatermark {
		t.Fatalf("status=%v", got)
	}
	if got := f.DecodeData([]byte("f"), false); got != envoy.StopAndBufferWatermark {
		t.Fatalf("status=%v", got)
	}
	if got := f.DecodeData([]byte("our"), true); got != envoy.Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.Result; got != 403 {
		t.Fatalf("reply=%d", got)
	}
	f.OnStreamComplete()
	audit.Mu.Lock()
	defer audit.Mu.Unlock()
	if len(audit.Records) != 1 || len(audit.Records[0].SubmittedForm.Body) != 0 || !audit.Records[0].SubmittedForm.Truncated || audit.Records[0].SubmittedForm.OriginalBodyBytes != 4 {
		t.Fatalf("records=%#v", audit.Records)
	}
}

func TestConfiguredRequestWithTrailersIsMediated(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: support.CFClient{Action: req.ActionAllow}, Store: &support.Store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, false); got != envoy.StopAndBufferWatermark {
		t.Fatalf("headers status=%v", got)
	}
	if got := f.DecodeData([]byte("chunk"), false); got != envoy.StopAndBufferWatermark {
		t.Fatalf("data status=%v", got)
	}
	if got := f.DecodeTrailers(); got != envoy.Running {
		t.Fatalf("trailers status=%v", got)
	}
	if got := <-cb.Result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
}

func TestActivationFailureIsLocalUnderEitherCFFailurePosture(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		for _, state := range []string{"valid", "expired", "revoked", "generation", "missing", "malformed"} {
			t.Run(string(posture)+"/"+state, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "activation.json")
				s := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
				switch state {
				case "expired":
					s.ExpiresAt = time.Now().Add(-time.Second)
				case "revoked":
					s.Revoked = true
				case "generation":
					s.Generation = "replacement"
				}
				if state != "missing" {
					support.WriteActivation(t, path, s)
				}
				if state == "malformed" {
					if err := os.WriteFile(path, []byte("invalid control"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				gate, err := runtimegate.NewFile(path, "epoch", "generation")
				if err != nil {
					t.Fatal(err)
				}
				client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
				cb := support.Callbacks{Result: make(chan int, 1)}
				f := envoy.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), ActivationGate: gate, Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: posture}}, cb)
				defer f.OnDestroy()
				f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true)
				code := support.AwaitActivationReply(t, cb.Result)
				if state == "valid" {
					if code != 0 || len(client.Requests) != 1 {
						t.Fatalf("valid activation rejected: status=%d CF=%d", code, len(client.Requests))
					}
				} else if code != 403 || len(client.Requests) != 0 {
					t.Fatalf("inactive request reached CF or upstream: status=%d CF=%d", code, len(client.Requests))
				}
			})
		}
	}
}

func TestHeldAllowCannotForwardAfterActivationRevocation(t *testing.T) {
	for _, change := range []string{"revoked", "generation", "missing", "expired", "reactivated"} {
		t.Run(change, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "activation.json")
			s := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
			support.WriteActivation(t, path, s)
			gate, err := runtimegate.NewFile(path, "epoch", "generation")
			if err != nil {
				t.Fatal(err)
			}
			started, release := make(chan cf.Request, 1), make(chan struct{})
			client := support.FinalCF(func(ctx context.Context, r cf.Request) (req.Action, error) {
				started <- r
				select {
				case <-release:
					return req.ActionAllow, nil
				case <-ctx.Done():
					return req.ActionUnspecified, ctx.Err()
				}
			})
			audit := &support.Store{}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := envoy.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), ActivationGate: gate, Mediation: mediation.Service{CF: client, Store: audit, FailurePosture: mediation.FailOpen}}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true)
			var submitted cf.Request
			select {
			case submitted = <-started:
			case <-time.After(time.Second):
				t.Fatal("CF did not start")
			}
			s.Revision++
			switch change {
			case "revoked", "reactivated":
				s.Revoked = true
			case "generation":
				s.Generation = "new-identity-generation"
			case "expired":
				s.ExpiresAt = time.Now().Add(-time.Second)
			}
			if change == "missing" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				support.WriteActivation(t, path, s)
			}
			if change == "reactivated" {
				if gate.Check() == nil {
					t.Fatal("revocation did not suspend gate")
				}
				s.Revision++
				s.Revoked = false
				support.WriteActivation(t, path, s)
				if err := gate.Check(); err != nil {
					t.Fatalf("new requests cannot resume: %v", err)
				}
			}
			close(release)
			if code := support.AwaitActivationReply(t, cb.Result); code != 403 {
				t.Fatalf("held allow reached upstream: status=%d", code)
			}
			f.OnStreamComplete()
			audit.Mu.Lock()
			defer audit.Mu.Unlock()
			if len(audit.Records) != 1 {
				t.Fatalf("final records=%d", len(audit.Records))
			}
			r := audit.Records[0]
			if r.MASID != submitted.MASID || r.SourceAgentID != submitted.SourceAgentID || r.DestinationAgentID != submitted.DestinationAgentID || r.AppliedOutcome != req.OutcomeDegraded || r.UpstreamInvocation != req.UpstreamNotCalled {
				t.Fatalf("wrong final identity or upstream result: %+v", r)
			}
		})
	}
}

func TestMissingActivationCannotReachCFUnderEitherFailurePosture(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		t.Run(string(posture), func(t *testing.T) {
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			filter := envoy.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: posture}}, cb)
			defer filter.OnDestroy()
			filter.DecodeHeaders(support.Headers{":path": "/v1/chat"}, true)
			if code := support.AwaitActivationReply(t, cb.Result); code != 403 || len(client.Requests) != 0 {
				t.Fatalf("missing activation reached CF or upstream: status=%d CF=%d", code, len(client.Requests))
			}
		})
	}
}

func TestDecisionDeadlineCannotReachCFOrUpstreamWhenInvalid(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		for _, deadline := range []string{"", "bad", "0", "-1", "1.5", strconv.FormatInt(time.Now().Add(-time.Second).UnixMilli(), 10)} {
			client := support.CaptureCF{Requests: make(chan cf.Request, 1)}
			cb := support.Callbacks{Result: make(chan int, 1)}
			f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: posture}}, cb)
			f.DecodeHeaders(support.Headers{":path": "/v1/chat", "x-ioc-decision-deadline-ms": deadline}, true)
			if code := <-cb.Result; code != 403 || len(client.Requests) != 0 {
				t.Fatalf("deadline=%q posture=%s code=%d CF=%d", deadline, posture, code, len(client.Requests))
			}
			f.OnDestroy()
		}
	}
}

func TestDecisionDeadlineIncludesBodyWaitAndDiscardsLateAllow(t *testing.T) {
	for _, stage := range []string{"body", "cf"} {
		cb := support.Callbacks{Result: make(chan int, 1)}
		calls := 0
		client := support.FinalCF(func(ctx context.Context, _ cf.Request) (req.Action, error) {
			calls++
			<-ctx.Done()
			return req.ActionAllow, nil
		})
		f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: mediation.FailOpen}}, cb)
		h := support.Headers{":path": "/v1/chat", "x-ioc-decision-deadline-ms": strconv.FormatInt(time.Now().Add(30*time.Millisecond).UnixMilli(), 10)}
		f.DecodeHeaders(h, stage == "cf")
		if stage == "body" {
			time.Sleep(40 * time.Millisecond)
			f.DecodeData(nil, true)
		}
		if code := <-cb.Result; code == 0 {
			t.Fatal("expired authorization reached upstream")
		}
		if stage == "body" && calls != 0 {
			t.Fatal("body wait reset deadline")
		}
		f.OnDestroy()
	}
}

func TestDecisionDeadlineClampsServerLimitAndIsRemovedBeforeForward(t *testing.T) {
	cb := support.Callbacks{Result: make(chan int, 1)}
	client := support.FinalCF(func(ctx context.Context, _ cf.Request) (req.Action, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 50*time.Millisecond {
			t.Error("caller extended server limit")
		}
		return req.ActionAllow, nil
	})
	f := support.NewHTTPFilter(envoy.Config{Routes: support.RouteConfig(), DecisionTimeout: 50 * time.Millisecond, Mediation: mediation.Service{CF: client, Store: &support.Store{}}}, cb)
	h := support.Headers{":path": "/v1/chat", "x-ioc-decision-deadline-ms": strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)}
	f.DecodeHeaders(h, true)
	if <-cb.Result != 0 || h.Get("x-ioc-decision-deadline-ms") != "" {
		t.Fatal("deadline leaked or allow failed")
	}
	f.OnDestroy()
}

type publication struct {
	calls   chan activity.Snapshot
	release chan struct{}
}

func (p publication) Publish(ctx context.Context, s activity.Snapshot, parent string) (activity.Reference, error) {
	p.calls <- s
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return activity.Reference{}, ctx.Err()
		}
	}
	return activity.Reference{TraceID: "0123456789abcdef0123456789abcdef", SpanID: "3333333333333333"}, nil
}

func boundaryFilter(t *testing.T, p activity.Publisher, limit int) (*envoy.HTTPFilter, support.Callbacks, support.CaptureCF) {
	t.Helper()
	b, err := mediation.NewBoundary(p, 200*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond, 1)
	if err != nil {
		t.Fatal(err)
	}
	routes := support.RouteConfig()
	routes.Routes[0].ActivityProfile = "boundary"
	cb := support.Callbacks{Result: make(chan int, 2)}
	client := support.CaptureCF{Requests: make(chan cf.Request, 2)}
	f := support.NewHTTPFilter(envoy.Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &support.Store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: limit, Boundary: b}, cb)
	t.Cleanup(f.OnDestroy)
	return f, cb, client
}

func TestBoundaryHTTPWaitsForFullPublication(t *testing.T) {
	p := publication{calls: make(chan activity.Snapshot, 1), release: make(chan struct{})}
	f, cb, client := boundaryFilter(t, p, 100)
	f.DecodeHeaders(support.Headers{":path": "/v1/chat", ":method": "POST", ":authority": "peer", "content-type": "application/json"}, false)
	f.DecodeData([]byte(`{"ask":`), false)
	if len(p.calls) != 0 || len(client.Requests) != 0 {
		t.Fatal("published incomplete request")
	}
	f.DecodeData([]byte(`"hello"}`), true)
	snapshot := <-p.calls
	if string(snapshot.Body) != `{"ask":"hello"}` || len(client.Requests) != 0 {
		t.Fatalf("invalid snapshot or premature CF: %s", snapshot.Body)
	}
	close(p.release)
	if <-cb.Result != 0 {
		t.Fatal("allow not forwarded")
	}
	if r := <-client.Requests; r.SpanID != "3333333333333333" {
		t.Fatalf("transport reference used: %+v", r)
	}
}

func TestBoundaryRejectsApplicationActivityBeforePublication(t *testing.T) {
	for _, body := range []string{
		`{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}`,
		`{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`,
		`{"params":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`,
		`{"params":{"_meta":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}`,
		`{"message":{"metadata":{"observe":{"traceparent":null}}}}`,
	} {
		t.Run(body, func(t *testing.T) {
			p := publication{calls: make(chan activity.Snapshot, 1)}
			f, cb, client := boundaryFilter(t, p, 1024)
			f.DecodeHeaders(support.Headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json"}, false)
			f.DecodeData([]byte(body), true)
			select {
			case code := <-cb.Result:
				if code != 400 {
					t.Fatalf("conflicting activity was not rejected: %d", code)
				}
			case <-time.After(time.Second):
				t.Fatal("no rejection for application activity")
			}
			if len(p.calls) != 0 || len(client.Requests) != 0 {
				t.Fatal("conflicting activity published or submitted to CF")
			}
		})
	}
}

func TestBoundaryOversizeNeverFailsOpen(t *testing.T) {
	p := publication{calls: make(chan activity.Snapshot, 1)}
	f, cb, client := boundaryFilter(t, p, 3)
	f.DecodeHeaders(support.Headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json"}, false)
	f.DecodeData([]byte(`{"ask":"hello"}`), true)
	if <-cb.Result != 413 || len(p.calls) != 0 || len(client.Requests) != 0 {
		t.Fatal("oversized request published or forwarded")
	}
}

func TestBoundaryBodyAcquisitionUsesHoldBudget(t *testing.T) {
	p := publication{calls: make(chan activity.Snapshot, 1)}
	f, cb, client := boundaryFilter(t, p, 100)
	f.DecodeHeaders(support.Headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json"}, false)
	select {
	case code := <-cb.Result:
		if code != 408 {
			t.Fatalf("timeout status %d", code)
		}
	case <-time.After(time.Second):
		t.Fatal("body acquisition did not expire")
	}
	f.DecodeData([]byte(`{}`), true)
	if len(p.calls) != 0 || len(client.Requests) != 0 {
		t.Fatal("late body resumed timed-out mediation")
	}
}
