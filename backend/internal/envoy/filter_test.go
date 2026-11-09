// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/testutil/auditpipeline"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type cfClient struct {
	action req.Action
	err    error
}

func (c cfClient) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	return c.action, c.err
}
func (cfClient) Close() error { return nil }

type captureCF struct{ requests chan cf.Request }

func (c captureCF) GetDisposition(_ context.Context, r cf.Request) (req.Action, error) {
	c.requests <- r
	return req.ActionAllow, nil
}
func (captureCF) Close() error { return nil }

func TestHTTPForwardsIncomingTraceAndSpan(t *testing.T) {
	for _, version := range []string{"00", "01"} {
		t.Run(version, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 100}, cb)
			defer f.OnDestroy()
			parent := version + "-0123456789abcdef0123456789abcdef-2222222222222222-01"
			h := headers{":path": "/v1/chat", "content-type": "application/json", "traceparent": parent}
			if got := f.DecodeHeaders(h, true); got != Running {
				t.Fatalf("status=%v", got)
			}
			if status := <-cb.result; status != 0 {
				t.Fatalf("reply=%d", status)
			}
			r := <-client.requests
			if r.TraceID != "0123456789abcdef0123456789abcdef" || r.SpanID != "2222222222222222" || h["traceparent"] != parent {
				t.Fatalf("reference changed: %+v headers=%v", r, h)
			}
		})
	}
}

func TestMalformedHTTPReferenceCannotFailOpen(t *testing.T) {
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}}, cb)
	defer f.OnDestroy()
	h := headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-0000000000000000-01"}
	f.DecodeHeaders(h, true)
	if <-cb.result != 403 || len(client.requests) != 0 || h["traceparent"] != "00-0123456789abcdef0123456789abcdef-0000000000000000-01" {
		t.Fatalf("invalid reference admitted or replaced: %v", h)
	}
}

func TestRouteClassificationAndSubjectsIgnoreCallerHeaders(t *testing.T) {
	for _, kind := range []string{cf.ItemKindToolCall, cf.ItemKindL9Message} {
		client := captureCF{requests: make(chan cf.Request, 1)}
		routes := routeConfig()
		routes.Routes[0].ItemKind = kind
		cb := callbacks{result: make(chan int, 1)}
		f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 100}, cb)
		defer f.OnDestroy()
		h := headers{":path": "/v1/chat?source_agent_id=attacker", ":authority": "attacker", "source_agent_id": "attacker", "destination_agent_id": "attacker", "ioc.item.kind": "spoofed", "ioc.transport": "slim"}
		if f.DecodeHeaders(h, true) != Running {
			t.Fatal("mediation did not start")
		}
		if <-cb.result != 0 {
			t.Fatal("unexpected denial")
		}
		r := <-client.requests
		if r.SourceAgentID != "source" || r.DestinationAgentID != "destination" || r.Extra[cf.KeyItemKind] != kind || r.Extra[cf.KeyTransport] != cf.TransportHTTP {
			t.Fatalf("caller changed configured subject or classification: %+v", r)
		}
	}
}

type blockingCFClient struct{ started chan struct{} }

func (c blockingCFClient) GetDisposition(ctx context.Context, _ cf.Request) (req.Action, error) {
	select {
	case c.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return req.ActionUnspecified, ctx.Err()
}
func (blockingCFClient) Close() error { return nil }

type store struct {
	mu      sync.Mutex
	records []req.Record
}

func (s *store) Create(_ context.Context, r req.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, r)
	return nil
}

type headers map[string]string

func (h headers) Get(key string) string { return h[key] }
func (h headers) Set(key, value string) { h[key] = value }
func (h headers) Del(key string)        { delete(h, key) }
func (h headers) Values(key string) []string {
	if value, ok := h[key]; ok {
		return []string{value}
	}
	return nil
}

func TestDecisionDeadlineCannotReachCFOrUpstreamWhenInvalid(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		for _, deadline := range []string{"", "bad", "0", "-1", "1.5", strconv.FormatInt(time.Now().Add(-time.Second).UnixMilli(), 10)} {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: posture}}, cb)
			f.DecodeHeaders(headers{":path": "/v1/chat", "x-ioc-decision-deadline-ms": deadline}, true)
			if code := <-cb.result; code != 403 || len(client.requests) != 0 {
				t.Fatalf("deadline=%q posture=%s code=%d CF=%d", deadline, posture, code, len(client.requests))
			}
			f.OnDestroy()
		}
	}
}

func TestDecisionDeadlineIncludesBodyWaitAndDiscardsLateAllow(t *testing.T) {
	for _, stage := range []string{"body", "cf"} {
		cb := callbacks{result: make(chan int, 1)}
		calls := 0
		client := finalCF(func(ctx context.Context, _ cf.Request) (req.Action, error) {
			calls++
			<-ctx.Done()
			return req.ActionAllow, nil
		})
		f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}}, cb)
		h := headers{":path": "/v1/chat", "x-ioc-decision-deadline-ms": strconv.FormatInt(time.Now().Add(30*time.Millisecond).UnixMilli(), 10)}
		f.DecodeHeaders(h, stage == "cf")
		if stage == "body" {
			time.Sleep(40 * time.Millisecond)
			f.DecodeData(nil, true)
		}
		if code := <-cb.result; code == 0 {
			t.Fatal("expired authorization reached upstream")
		}
		if stage == "body" && calls != 0 {
			t.Fatal("body wait reset deadline")
		}
		f.OnDestroy()
	}
}

func TestDecisionDeadlineClampsServerLimitAndIsRemovedBeforeForward(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	client := finalCF(func(ctx context.Context, _ cf.Request) (req.Action, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 50*time.Millisecond {
			t.Error("caller extended server limit")
		}
		return req.ActionAllow, nil
	})
	f := newTestHTTPFilter(Config{Routes: routeConfig(), DecisionTimeout: 50 * time.Millisecond, Mediation: mediation.Service{CF: client, Store: &store{}}}, cb)
	h := headers{":path": "/v1/chat", "x-ioc-decision-deadline-ms": strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)}
	f.DecodeHeaders(h, true)
	if <-cb.result != 0 || h.Get("x-ioc-decision-deadline-ms") != "" {
		t.Fatal("deadline leaked or allow failed")
	}
	f.OnDestroy()
}

type callbacks struct{ result chan int }

func (c callbacks) Continue()                           { c.result <- 0 }
func (c callbacks) SendLocalReply(status int, _ string) { c.result <- status }
func (c callbacks) PeerInfo() PeerInfo                  { return validPeer() }
func validPeer() PeerInfo {
	return PeerInfo{CertificateValidated: true, URISANs: []string{"spiffe://test/source"}, UpstreamCluster: "upstream"}
}

type orderedCallbacks struct {
	result chan int
	events chan string
}

func (c orderedCallbacks) Continue()          { c.result <- 0 }
func (c orderedCallbacks) PeerInfo() PeerInfo { return validPeer() }
func (c orderedCallbacks) SendLocalReply(status int, _ string) {
	c.events <- "reply"
	c.result <- status
}

type orderedStore struct{ events chan string }

func (s orderedStore) Create(context.Context, req.Record) error {
	s.events <- "record"
	return nil
}

func routeConfig() RouteTable {
	return RouteTable{Direction: "outbound", Routes: []Route{{Path: "/v1/chat", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", Protocol: "http", ItemKind: "tool_call", OperatingModel: "black-box", SourceURISAN: "spiffe://test/source", UpstreamCluster: "upstream"}}}
}

type boundCallbacks struct {
	callbacks
	peer PeerInfo
}

type changingPeerCallbacks struct {
	callbacks
	reads int
}

func (c *changingPeerCallbacks) PeerInfo() PeerInfo {
	c.reads++
	peer := validPeer()
	if c.reads > 1 {
		peer.UpstreamCluster = "changed-during-cf"
	}
	return peer
}

func TestChangedDestinationCannotReuseAllowDisposition(t *testing.T) {
	client := captureCF{requests: make(chan cf.Request, 1)}
	audit := &store{}
	cb := &changingPeerCallbacks{callbacks: callbacks{result: make(chan int, 1)}}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: audit}}, cb)
	f.DecodeHeaders(headers{":path": "/v1/chat"}, true)
	if code := <-cb.result; code != 403 {
		t.Fatalf("reply=%d", code)
	}
	f.OnStreamComplete()
	if len(client.requests) != 1 || len(audit.records) != 1 || audit.records[0].ReturnedDisposition != req.ActionAllow || audit.records[0].UpstreamInvocation != req.UpstreamNotCalled {
		t.Fatalf("records=%+v", audit.records)
	}
}

func (c boundCallbacks) PeerInfo() PeerInfo { return c.peer }

func TestPeerBindingRejectsBeforeCFDespiteFailOpenAndSpoofedHeaders(t *testing.T) {
	for _, peer := range []PeerInfo{
		{},
		{URISANs: []string{"spiffe://test/source"}, UpstreamCluster: "upstream"},
		{CertificateValidated: true, URISANs: []string{"spiffe://test/attacker"}, UpstreamCluster: "upstream"},
		{CertificateValidated: true, URISANs: []string{"spiffe://test/source"}, UpstreamCluster: "other"},
	} {
		client := captureCF{requests: make(chan cf.Request, 1)}
		audit := &store{}
		cb := boundCallbacks{callbacks{result: make(chan int, 1)}, peer}
		f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: audit, FailurePosture: mediation.FailOpen}}, cb)
		f.DecodeHeaders(headers{":path": "/v1/chat", "x-forwarded-client-cert": "URI=spiffe://test/source", "source_agent_id": "source", "upstream_cluster": "upstream"}, true)
		if code := <-cb.result; code != 403 {
			t.Fatalf("reply=%d", code)
		}
		f.OnStreamComplete()
		f.OnDestroy()
		if len(client.requests) != 0 {
			t.Fatal("invalid peer reached CF")
		}
		if len(audit.records) != 1 || audit.records[0].UpstreamInvocation != req.UpstreamNotCalled || audit.records[0].ReturnedDisposition != req.ActionUnspecified || audit.records[0].DegradationReason != "local_validation" {
			t.Fatalf("records=%+v", audit.records)
		}
	}
}

func TestLocalMetadataErrorsReturnExplicitDenialDespiteFailOpen(t *testing.T) {
	for _, cause := range []error{cf.ErrInvalidExtra, cf.ErrUnregisteredExtraKey} {
		cb := callbacks{result: make(chan int, 1)}
		audit := &store{}
		f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{err: cause}, Store: audit, FailurePosture: mediation.FailOpen}}, cb)
		f.DecodeHeaders(headers{":path": "/v1/chat"}, true)
		if code := <-cb.result; code != 403 {
			t.Fatalf("reply=%d", code)
		}
		f.OnStreamComplete()
		if len(audit.records) != 1 || audit.records[0].UpstreamInvocation != req.UpstreamNotCalled {
			t.Fatalf("records=%+v", audit.records)
		}
	}
}

func TestUnconfiguredRouteBypassesMediation(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/health"}, true); got != Continue {
		t.Fatalf("status=%v", got)
	}
	select {
	case value := <-cb.result:
		t.Fatalf("callback=%d", value)
	default:
	}
}

func TestEmptyRouteDirectionsLeaveCallerHTTPUnmediated(t *testing.T) {
	for _, direction := range []string{"inbound", "outbound"} {
		t.Run(direction, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			audit := &store{}
			cb := callbacks{result: make(chan int, 1)}
			f := newTestHTTPFilter(Config{Routes: RouteTable{Direction: direction, Routes: []Route{}}, Mediation: mediation.Service{CF: client, Store: audit}, MaxBodyBytes: 100}, cb)
			defer f.OnDestroy()
			h := headers{":path": "/ask", ":method": "POST", "content-type": "application/json"}
			if f.DecodeHeaders(h, false) != Continue || f.DecodeData([]byte(`{"question":"trip"}`), true) != Continue {
				t.Fatal("empty route direction intercepted caller HTTP")
			}
			if len(client.requests) != 0 || len(cb.result) != 0 || len(audit.records) != 0 {
				t.Fatal("empty route direction emitted mediation or audit")
			}
		})
	}
}

func TestConfiguredBlockRecordsOnlyAfterLocalReply(t *testing.T) {
	events := make(chan string, 2)
	cb := orderedCallbacks{result: make(chan int, 1), events: events}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionBlock}, Store: orderedStore{events: events}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 403 {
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

func TestStreamCompletionCancelsMediationWithoutCallingEnvoyAndRecordsFinalOutcome(t *testing.T) {
	started := make(chan struct{}, 1)
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: blockingCFClient{started: started}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("mediation did not start")
	}
	f.OnStreamComplete()
	select {
	case result := <-cb.result:
		t.Fatalf("callback=%d after stream completion", result)
	case <-time.After(100 * time.Millisecond):
	}
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.records) != 1 || audit.records[0].AppliedOutcome != req.OutcomeDegraded {
		t.Fatalf("records=%#v, want one degraded final record", audit.records)
	}
}

func TestConfiguredCFErrorFailsClosedWithAudited403(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{err: errors.New("unavailable")}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 403 {
		t.Fatalf("reply=%d", got)
	}
	f.OnStreamComplete()
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.records) != 1 || audit.records[0].AppliedOutcome != req.OutcomeDegraded || audit.records[0].DegradationReason != "posture=fail_closed trigger=cf_error" {
		t.Fatalf("records=%#v", audit.records)
	}
}

func TestConfiguredCFErrorFailsOpenWhenExplicitlyConfigured(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{err: status.Error(codes.Unavailable, "unavailable")}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
	f.EncodeHeaders(true)
	f.CompleteUpstreamResponse()
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.records) != 1 || audit.records[0].AppliedOutcome != req.OutcomeDegraded || audit.records[0].DegradationReason != "posture=fail_open trigger=cf_unreachable" || audit.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v", audit.records)
	}
}

func TestConfiguredDeferredActionReplies502(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionInject}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 502 {
		t.Fatalf("reply=%d", got)
	}
}

func TestConfiguredBodyAboveLimitIsTruncatedButStillMediatedAndAudited(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionBlock}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 3}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, false); got != StopAndBufferWatermark {
		t.Fatalf("status=%v", got)
	}
	if got := f.DecodeData([]byte("f"), false); got != StopAndBufferWatermark {
		t.Fatalf("status=%v", got)
	}
	if got := f.DecodeData([]byte("our"), true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 403 {
		t.Fatalf("reply=%d", got)
	}
	f.OnStreamComplete()
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.records) != 1 || len(audit.records[0].SubmittedForm.Body) != 0 || !audit.records[0].SubmittedForm.Truncated || audit.records[0].SubmittedForm.OriginalBodyBytes != 4 {
		t.Fatalf("records=%#v", audit.records)
	}
}

func TestConfiguredRequestWithTrailersIsMediated(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, false); got != StopAndBufferWatermark {
		t.Fatalf("headers status=%v", got)
	}
	if got := f.DecodeData([]byte("chunk"), false); got != StopAndBufferWatermark {
		t.Fatalf("data status=%v", got)
	}
	if got := f.DecodeTrailers(); got != Running {
		t.Fatalf("trailers status=%v", got)
	}
	if got := <-cb.result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
}

func TestResponseBodyMarksAllowedAuditCompleted(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
	if got := f.EncodeHeaders(false); got != Continue {
		t.Fatalf("status=%v", got)
	}
	if got := f.EncodeData(true); got != Continue {
		t.Fatalf("status=%v", got)
	}
	f.CompleteUpstreamResponse()
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if audit.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("record=%#v", audit.records[0])
	}
}

func TestResponseTrailersMarkAllowedAuditCompleted(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if f.DecodeHeaders(headers{":path": "/v1/chat"}, true) != Running || <-cb.result != 0 {
		t.Fatal("allow mediation did not continue")
	}
	f.EncodeHeaders(false)
	f.EncodeTrailers()
	f.CompleteUpstreamResponse()
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.records) != 1 || audit.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v", audit.records)
	}
}

func TestLocalResponseAfterAllowKeepsAuditAttempted(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if f.DecodeHeaders(headers{":path": "/v1/chat"}, true) != Running || <-cb.result != 0 {
		t.Fatal("allow mediation did not continue")
	}
	// Envoy encodes router-generated errors through this callback too. The
	// transport-neutral filter must not treat that as an upstream response.
	f.EncodeHeaders(true)
	f.OnStreamComplete()
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.records) != 1 || audit.records[0].UpstreamInvocation != req.UpstreamAttempted {
		t.Fatalf("records=%#v", audit.records)
	}
}

func TestAbortedUpstreamRecordsAllowedAttempt(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if f.DecodeHeaders(headers{":path": "/v1/chat"}, true) != Running || <-cb.result != 0 {
		t.Fatal("allow mediation did not continue")
	}
	// No response callback means Envoy did not observe a completed upstream
	// response (for example, a reset after forwarding the request).
	f.OnStreamComplete()
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.records) != 1 || audit.records[0].AppliedOutcome != req.OutcomeAllowed || audit.records[0].UpstreamInvocation != req.UpstreamAttempted {
		t.Fatalf("records=%#v", audit.records)
	}
}

type finalCF func(context.Context, cf.Request) (req.Action, error)

func (f finalCF) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }
func (finalCF) Close() error                                                         { return nil }

func TestEnvoyFinalEvidenceThroughController(t *testing.T) {
	for _, mode := range []string{"allow", "block", "fail_open", "fail_closed", "peer_changed", "destroy_allow", "destroy_fail_open"} {
		t.Run(mode, func(t *testing.T) {
			pipeline := auditpipeline.New(t)
			cb := callbacks{result: make(chan int, 2)}
			var callbacksImpl Callbacks = cb
			if mode == "peer_changed" {
				callbacksImpl = &changingPeerCallbacks{callbacks: cb}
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
			var f *HTTPFilter
			client := finalCF(func(context.Context, cf.Request) (req.Action, error) {
				if mode == "destroy_allow" || mode == "destroy_fail_open" {
					f.OnDestroy()
				}
				if action == req.ActionUnspecified {
					return action, status.Error(codes.Unavailable, "CF offline")
				}
				return action, nil
			})
			f = newTestHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: pipeline.Delivery, FailurePosture: posture}}, callbacksImpl)
			f.DecodeHeaders(headers{":path": "/v1/chat"}, true)
			if mode != "destroy_allow" && mode != "destroy_fail_open" {
				select {
				case code := <-cb.result:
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
			case code := <-cb.result:
				t.Fatalf("unexpected extra/teardown callback: %d", code)
			default:
			}
		})
	}
}

func TestRepeatedLocalPathUsesNativeDestinationBeforeCF(t *testing.T) {
	identity := &WorkloadIdentity{MASID: "mas", SourceAgentID: "src", Namespace: "team", ServiceAccount: "agent", DeploymentUID: "dep"}
	routes := RouteTable{Direction: "outbound"}
	for _, name := range []string{"one", "two"} {
		routes.Routes = append(routes.Routes, Route{Path: "/message:send", MASID: "mas", SourceAgentID: "src", DestinationAgentID: name, Protocol: "http", ItemKind: "tool_call", OperatingModel: "black-box", SourceMode: "istio_local_workload", LocalWorkload: identity, UpstreamCluster: "outbound|8000||" + name + ".team.svc.cluster.local"})
	}
	for _, destination := range []string{"one", "two", "attacker"} {
		t.Run(destination, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := boundCallbacks{callbacks{result: make(chan int, 1)}, PeerInfo{LocalWorkload: identity, UpstreamCluster: "outbound|8000||" + destination + ".team.svc.cluster.local"}}
			f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}}, cb)
			f.DecodeHeaders(headers{":path": "/message:send", "upstream_cluster": "outbound|8000||one.team.svc.cluster.local"}, true)
			code := <-cb.result
			if destination == "attacker" {
				if code != 403 || len(client.requests) != 0 {
					t.Fatal("unexpected native cluster reached CF")
				}
			} else {
				if code != 0 || len(client.requests) != 1 {
					t.Fatalf("reply=%d requests=%d", code, len(client.requests))
				}
				request := <-client.requests
				if request.DestinationAgentID != destination {
					t.Fatalf("wrong destination: %+v", request)
				}
			}
			f.OnDestroy()
		})
	}
}

// Transport tests isolate mediation from controller admission; activation tests
// exercise the real gate and call the production constructor directly.
type testActiveGate struct{}

func (testActiveGate) Check() error { return nil }
func newTestHTTPFilter(cfg Config, callbacks Callbacks) *HTTPFilter {
	if cfg.ActivationGate == nil {
		cfg.ActivationGate = testActiveGate{}
	}
	return NewHTTPFilter(cfg, callbacks)
}

func (testActiveGate) Checkpoint() (uint64, error) { return 1, nil }
func (testActiveGate) CheckCheckpoint(token uint64) error {
	if token != 1 {
		return errors.New("invalid test admission")
	}
	return nil
}

func (testActiveGate) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "test", Generation: "test", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, nil
}
