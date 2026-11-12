// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package mediation_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	mediation "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"reflect"
	"regexp"
	"testing"
	"time"
)

type fakeCF struct {
	action req.Action
	err    error
	got    cf.Request
}

func (f *fakeCF) GetDisposition(_ context.Context, in cf.Request) (req.Action, error) {
	f.got = in
	return f.action, f.err
}

func (f *fakeCF) Close() error { return nil }

type memoryStore struct {
	records []req.Record
	create  error
}

func (s *memoryStore) Create(_ context.Context, r req.Record) error {
	if s.create != nil {
		return s.create
	}
	s.records = append(s.records, r)
	return nil
}

func input() mediation.Input {
	return mediation.Input{
		Metadata: mediation.Metadata{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", Protocol: "http", Route: "/v1/chat", ItemKind: "tool_call", OperatingModel: "black-box", Transport: cf.TransportHTTP},
		TraceID:  "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", ContentType: "application/json", Body: []byte(`{"message":"hello"}`),
	}
}

func TestMediateAllowAppendsOnlyAfterUpstreamCompletes(t *testing.T) {
	store := &memoryStore{}
	client := &fakeCF{action: req.ActionAllow}
	d, err := (mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if err != nil || !d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if !reflect.DeepEqual(client.got, cf.Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: input().TraceID, SpanID: input().SpanID, Extra: map[string]string{cf.KeyTransport: cf.TransportHTTP, cf.KeyItemKind: cf.ItemKindToolCall}}) {
		t.Fatalf("CF request=%#v", client.got)
	}
	if len(store.records) != 0 {
		t.Fatalf("records=%#v, want no partial record", store.records)
	}
	if err := (mediation.Service{Store: store}).CompleteUpstream(context.Background(), d.Record); err != nil {
		t.Fatalf("CompleteUpstream: %v", err)
	}
	if len(store.records) != 1 || store.records[0].AppliedOutcome != req.OutcomeAllowed || store.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v", store.records)
	}
	if string(store.records[0].SubmittedForm.Body) != `{"message":"hello"}` {
		t.Fatalf("capture=%#v", store.records[0].SubmittedForm)
	}
}

func TestMediateBlockNeverMarksUpstreamAttempted(t *testing.T) {
	store := &memoryStore{}
	d, err := (mediation.Service{CF: &fakeCF{action: req.ActionBlock}, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if err != nil || d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if len(store.records) != 0 {
		t.Fatalf("records=%#v, want no record before the transport applies the block", store.records)
	}
	if d.Record.AppliedOutcome != req.OutcomeBlocked || d.Record.UpstreamInvocation != req.UpstreamNotCalled {
		t.Fatalf("record=%#v", d.Record)
	}
}

func TestMediateCFErrorIsDegradedAndFailClosed(t *testing.T) {
	store := &memoryStore{}
	cfErr := errors.New("cf unavailable")
	d, err := (mediation.Service{CF: &fakeCF{err: cfErr}, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if !errors.Is(err, cfErr) {
		t.Fatalf("error=%v", err)
	}
	if len(store.records) != 0 {
		t.Fatalf("records=%#v, want no record before the transport applies fail-closed", store.records)
	}
	if d.Record.AppliedOutcome != req.OutcomeDegraded || d.Record.ReturnedDisposition != req.ActionUnspecified {
		t.Fatalf("record=%#v", d.Record)
	}
}

func TestLocalValidationNeverFailsOpen(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		for _, cause := range []error{cf.ErrInvalidExtra, cf.ErrUnregisteredExtraKey} {
			d, err := (mediation.Service{CF: &fakeCF{err: fmt.Errorf("wrapped: %w", cause)}, Store: &memoryStore{}, FailurePosture: posture}).Mediate(context.Background(), input())
			if d.Allow || !errors.Is(err, cause) || !errors.Is(err, mediation.ErrInvalidInput) || d.Record.ReturnedDisposition != req.ActionUnspecified || d.Record.UpstreamInvocation != req.UpstreamNotCalled || d.Record.DegradationReason != "local_validation" {
				t.Fatalf("posture=%s decision=%+v err=%v", posture, d, err)
			}
		}
	}
}

func TestRealClientRejectsMetadataWithoutRPCOrFailOpen(t *testing.T) {
	for _, extra := range []map[string]string{{"unregistered": "value"}, {cf.KeySLIMSource: "wrong-on-http"}} {
		in := input()
		in.Metadata.Extra = extra
		// A nil RPC would panic if validation let the request reach the wire.
		d, err := (mediation.Service{CF: cf.NewForClient(nil, 0), Store: &memoryStore{}, FailurePosture: mediation.FailOpen}).Mediate(context.Background(), in)
		if !errors.Is(err, mediation.ErrInvalidInput) || d.Allow || d.Record.UpstreamInvocation != req.UpstreamNotCalled {
			t.Fatalf("decision=%+v err=%v", d, err)
		}
	}
}

func TestMediateCFErrorFailOpenAppendsDegradedAttemptBeforeAllowing(t *testing.T) {
	store := &memoryStore{}
	d, err := (mediation.Service{CF: &fakeCF{err: status.Error(codes.Unavailable, "cf unavailable")}, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}, FailurePosture: mediation.FailOpen}).Mediate(context.Background(), input())
	if err != nil || !d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if len(store.records) != 0 {
		t.Fatalf("records=%#v, want no pre-upstream record", store.records)
	}
	if err := (mediation.Service{Store: store}).CompleteUpstream(context.Background(), d.Record); err != nil {
		t.Fatal(err)
	}
	if len(store.records) != 1 || store.records[0].AppliedOutcome != req.OutcomeDegraded || store.records[0].DegradationReason != "posture=fail_open trigger=cf_unreachable" || store.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v", store.records)
	}
}

func TestMediateClassifiesCFDegradationTriggers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		trigger string
	}{
		{name: "timeout", err: status.Error(codes.DeadlineExceeded, "deadline"), trigger: "cf_timeout"},
		{name: "unreachable", err: status.Error(codes.Unavailable, "unavailable"), trigger: "cf_unreachable"},
		{name: "reference unresolved", err: status.Error(codes.NotFound, "missing"), trigger: "cf_reference_unresolved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryStore{}
			d, err := (mediation.Service{CF: &fakeCF{err: tc.err}, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
			if err == nil || len(store.records) != 0 || d.Record.DegradationReason != "posture=fail_closed trigger="+tc.trigger {
				t.Fatalf("decision=%#v err=%v records=%#v", d, err, store.records)
			}
		})
	}
}

func TestMediateRejectsDeferredDisposition(t *testing.T) {
	store := &memoryStore{}
	d, err := (mediation.Service{CF: &fakeCF{action: req.ActionModify}, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if !errors.Is(err, mediation.ErrUnsupportedDisposition) {
		t.Fatalf("error=%v", err)
	}
	if len(store.records) != 0 || d.Record.AppliedOutcome != req.OutcomeUnsupported {
		t.Fatalf("decision=%#v records=%#v", d, store.records)
	}
}

func TestAuthorizeDoesNotAssertApplication(t *testing.T) {
	for _, tc := range []struct {
		action req.Action
		err    error
	}{{req.ActionAllow, nil}, {req.ActionBlock, nil}, {req.ActionModify, nil}, {req.ActionUnspecified, errors.New("CF unavailable")}} {
		service := mediation.Service{CF: &fakeCF{action: tc.action, err: tc.err}, Store: &memoryStore{}}
		d, _ := service.Authorize(context.Background(), input())
		if d.Record.AppliedOutcome != req.OutcomeUnspecified || d.Record.UpstreamInvocation != req.UpstreamUnspecified {
			t.Fatalf("authorization fabricated application: %+v", d)
		}
		if d.Allow != (tc.action == req.ActionAllow && tc.err == nil) {
			t.Fatalf("incorrect decision: %+v", d)
		}
	}
}

// A missing audit envelope would make the evidence API unable to prove which
// SLIM endpoints the proxy submitted to CF.
func TestMediateRecordsTheNormalizedEnforcementExtra(t *testing.T) {
	store := &memoryStore{}
	client := &fakeCF{action: req.ActionAllow}
	in := input()
	in.Metadata.Transport = cf.TransportSLIM
	in.Metadata.Extra = map[string]string{
		cf.KeySLIMSource:      "acme/prod/triage",
		cf.KeySLIMDestination: "acme/prod/remediation",
		cf.KeySLIMSessionID:   "session-42",
	}

	d, err := (mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), in)
	if err != nil || !d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	want := map[string]string{
		cf.KeyTransport:       cf.TransportSLIM,
		cf.KeyItemKind:        cf.ItemKindToolCall,
		cf.KeySLIMSource:      "acme/prod/triage",
		cf.KeySLIMDestination: "acme/prod/remediation",
		cf.KeySLIMSessionID:   "session-42",
	}
	if !reflect.DeepEqual(d.Record.Extra, want) {
		t.Fatalf("record extra=%#v, want %#v", d.Record.Extra, want)
	}
	if !reflect.DeepEqual(client.got.Extra, want) {
		t.Fatalf("CF extra=%#v, want %#v", client.got.Extra, want)
	}
}

func TestMediateCFIsAlwaysCalledRegardlessOfStoreErrors(t *testing.T) {
	store := &memoryStore{create: errors.New("postgres unavailable")}
	client := &fakeCF{action: req.ActionAllow}
	d, err := (mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if err != nil || !d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if err := (mediation.Service{Store: store}).CompleteUpstream(context.Background(), d.Record); err == nil {
		t.Fatal("expected final audit error")
	}
	if reflect.DeepEqual(client.got, cf.Request{}) {
		t.Fatalf("CF was not called")
	}
}

func TestCompleteUpstreamAppendsCompletedRecord(t *testing.T) {
	store := &memoryStore{}
	record := req.Record{UpstreamInvocation: req.UpstreamAttempted}
	err := (mediation.Service{Store: store}).CompleteUpstream(context.Background(), record)
	if err != nil || len(store.records) != 1 || store.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v err=%v", store.records, err)
	}
}

func TestFinalAuditPreservesCFActivityReference(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action req.Action
		err    error
	}{
		{"allow", req.ActionAllow, nil}, {"block", req.ActionBlock, nil}, {"CF failure", req.ActionUnspecified, status.Error(codes.Unavailable, "unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryStore{}
			client := &fakeCF{action: tc.action, err: tc.err}
			svc := mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024}}
			d, _ := svc.Mediate(context.Background(), input())
			if d.Allow {
				if err := svc.CompleteUpstream(context.Background(), d.Record); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := svc.RecordFinal(context.Background(), d.Record); err != nil {
					t.Fatal(err)
				}
			}
			if len(store.records) != 1 || store.records[0].TraceID != client.got.TraceID || store.records[0].SpanID != client.got.SpanID || store.records[0].SpanID != input().SpanID {
				t.Fatalf("records=%#v CF=%#v", store.records, client.got)
			}
		})
	}
}

func TestMiddlewareRejectedRouteRoundTrip(t *testing.T) {
	for _, referenced := range []bool{false, true} {
		input := mediation.Input{Metadata: mediation.Metadata{MASID: "canonical-mas", SourceAgentID: "canonical-source", Transport: "http", Extra: map[string]string{"ioc.adapter": "openshell_middleware"}}}
		if referenced {
			input.TraceID, input.SpanID = "0123456789abcdef0123456789abcdef", "0123456789abcdef"
		}
		decision, _ := (mediation.Service{}).RejectAuthorization(input, errors.New("unregistered route"))
		r := decision.Record
		r.RecordedAt = r.RecordedAt.UTC()
		r.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "request-1", GatewayID: "gateway", SandboxID: "sandbox", Method: "POST", Scheme: "https", Host: "unknown.example", Port: 443, Path: "/unknown"}}
		got, err := auditcodec.Validate(r)
		if err != nil || !reflect.DeepEqual(got, r) {
			t.Fatalf("rejected route roundtrip referenced=%v: %+v %v", referenced, got, err)
		}
		if got.DestinationAgentID != "" || len(got.SubmittedForm.Body) != 0 || got.TraceID != input.TraceID || got.SpanID != input.SpanID {
			t.Fatalf("rejected route fabricated destination/activity/content: %+v", got)
		}
	}
}

func TestCaptureRedactsThenTruncatesLocally(t *testing.T) {
	policy := mediation.CapturePolicy{MaxBytes: 12, Redactors: []*regexp.Regexp{regexp.MustCompile(`token=[^&]+`)}}
	captured := policy.Capture("application/x-www-form-urlencoded", []byte("token=secret&message=hello"))
	if string(captured.Body) != "[REDACTED]&m" || !captured.Redacted || !captured.Truncated || captured.OriginalBodyBytes != 26 {
		t.Fatalf("captured=%#v", captured)
	}
}

func TestCaptureObservedDropsPartialBodyWhenTruncated(t *testing.T) {
	captured := (mediation.CapturePolicy{MaxBytes: 12, Redactors: []*regexp.Regexp{regexp.MustCompile(`"secret":"[^"]+"`)}}).CaptureObserved("application/json", []byte(`{"secret":"partial`), 32, true)
	if len(captured.Body) != 0 || !captured.Truncated || captured.OriginalBodyBytes != 32 {
		t.Fatalf("captured=%#v", captured)
	}
}

type boundaryPublisher struct {
	calls    *[]string
	err      error
	observed activity.Snapshot
}

func (p *boundaryPublisher) Publish(ctx context.Context, s activity.Snapshot, parent string) (activity.Reference, error) {
	*p.calls = append(*p.calls, "export")
	p.observed = s
	return activity.Reference{TraceID: "0123456789abcdef0123456789abcdef", SpanID: "3333333333333333"}, p.err
}

type boundaryCF struct {
	calls    *[]string
	received cf.Request
	err      error
}

func (c *boundaryCF) GetDisposition(ctx context.Context, r cf.Request) (req.Action, error) {
	*c.calls = append(*c.calls, "cf")
	c.received = r
	return req.ActionAllow, c.err
}

func TestBoundarySuccessfulExportRemainsAcceptedOnCFFailure(t *testing.T) {
	calls := []string{}
	p := &boundaryPublisher{calls: &calls}
	c := &boundaryCF{calls: &calls, err: errors.New("CF unavailable")}
	b, _ := mediation.NewBoundary(p, time.Second, 200*time.Millisecond, 200*time.Millisecond, 1)
	in := mediation.Input{Metadata: mediation.Metadata{MASID: "m", SourceAgentID: "s", DestinationAgentID: "d", Transport: cf.TransportHTTP, ItemKind: cf.ItemKindToolCall}, Body: []byte(`{}`)}
	d, _ := b.Mediate(context.Background(), mediation.Service{CF: c, Store: &memoryStore{}}, in, activity.Snapshot{MASID: "m", Source: "s", Destination: "d", Body: in.Body}, "")
	if d.Record.BoundaryEvidence["export_outcome"] != "accepted" {
		t.Fatalf("CF failure misclassified as export failure: %+v", d.Record)
	}
}

func (*boundaryCF) Close() error { return nil }

func TestBoundaryPublishesBeforeReferenceOnlyDecision(t *testing.T) {
	calls := []string{}
	publisher := &boundaryPublisher{calls: &calls}
	client := &boundaryCF{calls: &calls}
	s := mediation.Service{CF: client, Store: &memoryStore{}}
	in := mediation.Input{Metadata: mediation.Metadata{MASID: "m", SourceAgentID: "s", DestinationAgentID: "d", Transport: cf.TransportHTTP, ItemKind: cf.ItemKindToolCall}, Body: []byte(`{"ask":"hello"}`), ContentType: "application/json"}
	boundary, err := mediation.NewBoundary(publisher, time.Second, 200*time.Millisecond, 200*time.Millisecond, 2)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	decision, err := boundary.Mediate(ctx, s, in, activity.Snapshot{Body: in.Body, MASID: "m", Source: "s", Destination: "d"}, "")
	if err != nil || !decision.Allow || !reflect.DeepEqual(calls, []string{"export", "cf"}) {
		t.Fatalf("calls=%v decision=%+v err=%v", calls, decision, err)
	}
	if client.received.SpanID != "3333333333333333" || len(client.received.Extra) != 2 || publisher.observed.Destination != "d" {
		t.Fatalf("incorrect reference-only submit: %+v", client.received)
	}
}

func TestBoundaryPublicationFailureNeverCallsCF(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		posture mediation.FailurePosture
		allow   bool
	}{
		{"closed outage", activity.ErrUnavailable, mediation.FailClosed, false}, {"open outage", activity.ErrUnavailable, mediation.FailOpen, true},
		{"open invalid", activity.ErrInvalidEvidence, mediation.FailOpen, false}, {"open canceled", context.Canceled, mediation.FailOpen, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := []string{}
			p := &boundaryPublisher{calls: &calls, err: tc.err}
			c := &boundaryCF{calls: &calls}
			b, _ := mediation.NewBoundary(p, time.Second, 200*time.Millisecond, 200*time.Millisecond, 1)
			in := mediation.Input{Metadata: mediation.Metadata{MASID: "m", SourceAgentID: "s", DestinationAgentID: "d"}, Body: []byte(`{}`)}
			decision, err := b.Mediate(context.Background(), mediation.Service{CF: c, Store: &memoryStore{}, FailurePosture: tc.posture}, in, activity.Snapshot{MASID: "m", Source: "s", Destination: "d", Body: in.Body}, "")
			if decision.Allow != tc.allow || !reflect.DeepEqual(calls, []string{"export"}) || (err == nil) != tc.allow || decision.Record.UpstreamInvocation == req.UpstreamCompleted {
				t.Fatalf("decision=%+v calls=%v err=%v", decision, calls, err)
			}
		})
	}
}

func TestBoundaryRejectsTruncatedOrDifferentSnapshot(t *testing.T) {
	calls := []string{}
	p := &boundaryPublisher{calls: &calls}
	b, _ := mediation.NewBoundary(p, time.Second, 200*time.Millisecond, 200*time.Millisecond, 1)
	in := mediation.Input{Metadata: mediation.Metadata{MASID: "m", SourceAgentID: "s", DestinationAgentID: "d"}, SpanID: "2222222222222222", Body: []byte(`{}`), BodyTruncated: true}
	d, err := b.Mediate(context.Background(), mediation.Service{Store: &memoryStore{}, FailurePosture: mediation.FailOpen}, in, activity.Snapshot{MASID: "m", Source: "s", Destination: "other", Body: in.Body}, "")
	if !errors.Is(err, mediation.ErrInvalidInput) || d.Allow || len(calls) != 0 || d.Record.SpanID != "" {
		t.Fatalf("invalid snapshot admitted: %+v %v", d, err)
	}
}
