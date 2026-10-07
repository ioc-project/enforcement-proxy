package mediation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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

func input() Input {
	return Input{
		Metadata: Metadata{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", Protocol: "http", Route: "/v1/chat", ItemKind: "tool_call", OperatingModel: "black-box", Transport: cf.TransportHTTP},
		TraceID:  "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", ContentType: "application/json", Body: []byte(`{"message":"hello"}`),
	}
}

func TestMediateAllowAppendsOnlyAfterUpstreamCompletes(t *testing.T) {
	store := &memoryStore{}
	client := &fakeCF{action: req.ActionAllow}
	d, err := (Service{CF: client, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if err != nil || !d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if !reflect.DeepEqual(client.got, cf.Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: input().TraceID, SpanID: input().SpanID, Extra: map[string]string{cf.KeyTransport: cf.TransportHTTP, cf.KeyItemKind: cf.ItemKindToolCall}}) {
		t.Fatalf("CF request=%#v", client.got)
	}
	if len(store.records) != 0 {
		t.Fatalf("records=%#v, want no partial record", store.records)
	}
	if err := (Service{Store: store}).CompleteUpstream(context.Background(), d.Record); err != nil {
		t.Fatalf("CompleteUpstream: %v", err)
	}
	if len(store.records) != 1 || store.records[0].AppliedOutcome != req.OutcomeAllowed || store.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v", store.records)
	}
	if string(store.records[0].SubmittedForm.Body) != `{"message":"hello"}` {
		t.Fatalf("capture=%#v", store.records[0].SubmittedForm)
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

	d, err := (Service{CF: client, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), in)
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

func TestMediateBlockNeverMarksUpstreamAttempted(t *testing.T) {
	store := &memoryStore{}
	d, err := (Service{CF: &fakeCF{action: req.ActionBlock}, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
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
	d, err := (Service{CF: &fakeCF{err: cfErr}, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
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
	for _, posture := range []FailurePosture{FailClosed, FailOpen} {
		for _, cause := range []error{cf.ErrInvalidExtra, cf.ErrUnregisteredExtraKey} {
			d, err := (Service{CF: &fakeCF{err: fmt.Errorf("wrapped: %w", cause)}, Store: &memoryStore{}, FailurePosture: posture}).Mediate(context.Background(), input())
			if d.Allow || !errors.Is(err, cause) || !errors.Is(err, ErrInvalidInput) || d.Record.ReturnedDisposition != req.ActionUnspecified || d.Record.UpstreamInvocation != req.UpstreamNotCalled || d.Record.DegradationReason != "local_validation" {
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
		d, err := (Service{CF: cf.NewForClient(nil, 0), Store: &memoryStore{}, FailurePosture: FailOpen}).Mediate(context.Background(), in)
		if !errors.Is(err, ErrInvalidInput) || d.Allow || d.Record.UpstreamInvocation != req.UpstreamNotCalled {
			t.Fatalf("decision=%+v err=%v", d, err)
		}
	}
}

func TestMediateCFErrorFailOpenAppendsDegradedAttemptBeforeAllowing(t *testing.T) {
	store := &memoryStore{}
	d, err := (Service{CF: &fakeCF{err: status.Error(codes.Unavailable, "cf unavailable")}, Store: store, Capture: CapturePolicy{MaxBytes: 1024}, FailurePosture: FailOpen}).Mediate(context.Background(), input())
	if err != nil || !d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if len(store.records) != 0 {
		t.Fatalf("records=%#v, want no pre-upstream record", store.records)
	}
	if err := (Service{Store: store}).CompleteUpstream(context.Background(), d.Record); err != nil {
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
			d, err := (Service{CF: &fakeCF{err: tc.err}, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
			if err == nil || len(store.records) != 0 || d.Record.DegradationReason != "posture=fail_closed trigger="+tc.trigger {
				t.Fatalf("decision=%#v err=%v records=%#v", d, err, store.records)
			}
		})
	}
}

func TestMediateRejectsDeferredDisposition(t *testing.T) {
	store := &memoryStore{}
	d, err := (Service{CF: &fakeCF{action: req.ActionModify}, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if !errors.Is(err, ErrUnsupportedDisposition) {
		t.Fatalf("error=%v", err)
	}
	if len(store.records) != 0 || d.Record.AppliedOutcome != req.OutcomeUnsupported {
		t.Fatalf("decision=%#v records=%#v", d, store.records)
	}
}

func TestMediateCFIsAlwaysCalledRegardlessOfStoreErrors(t *testing.T) {
	store := &memoryStore{create: errors.New("postgres unavailable")}
	client := &fakeCF{action: req.ActionAllow}
	d, err := (Service{CF: client, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if err != nil || !d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if err := (Service{Store: store}).CompleteUpstream(context.Background(), d.Record); err == nil {
		t.Fatal("expected final audit error")
	}
	if reflect.DeepEqual(client.got, cf.Request{}) {
		t.Fatalf("CF was not called")
	}
}

func TestCompleteUpstreamAppendsCompletedRecord(t *testing.T) {
	store := &memoryStore{}
	record := req.Record{UpstreamInvocation: req.UpstreamAttempted}
	err := (Service{Store: store}).CompleteUpstream(context.Background(), record)
	if err != nil || len(store.records) != 1 || store.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v err=%v", store.records, err)
	}
}

func TestCaptureRedactsThenTruncatesLocally(t *testing.T) {
	policy := CapturePolicy{MaxBytes: 12, Redactors: []*regexp.Regexp{regexp.MustCompile(`token=[^&]+`)}}
	captured := policy.Capture("application/x-www-form-urlencoded", []byte("token=secret&message=hello"))
	if string(captured.Body) != "[REDACTED]&m" || !captured.Redacted || !captured.Truncated || captured.OriginalBodyBytes != 26 {
		t.Fatalf("captured=%#v", captured)
	}
}

func TestCaptureObservedDropsPartialBodyWhenTruncated(t *testing.T) {
	captured := (CapturePolicy{MaxBytes: 12, Redactors: []*regexp.Regexp{regexp.MustCompile(`"secret":"[^"]+"`)}}).CaptureObserved("application/json", []byte(`{"secret":"partial`), 32, true)
	if len(captured.Body) != 0 || !captured.Truncated || captured.OriginalBodyBytes != 32 {
		t.Fatalf("captured=%#v", captured)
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
			svc := Service{CF: client, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}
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
