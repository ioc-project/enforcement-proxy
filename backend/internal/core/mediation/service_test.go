package mediation

import (
	"context"
	"errors"
	"regexp"
	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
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
	update  error
}

func (s *memoryStore) Create(_ context.Context, r req.Record) error {
	if s.create != nil {
		return s.create
	}
	s.records = append(s.records, r)
	return nil
}

func (s *memoryStore) Update(_ context.Context, r req.Record) error {
	if s.update != nil {
		return s.update
	}
	s.records[len(s.records)-1] = r
	return nil
}

func input() Input {
	return Input{
		Metadata: Metadata{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", Protocol: "http", Route: "/v1/chat", ItemKind: "http", OperatingModel: "black-box"},
		TraceID:  "0123456789abcdef0123456789abcdef", ContentType: "application/json", Body: []byte(`{"message":"hello"}`),
	}
}

func TestMediateAllowPersistsAttemptBeforeContinuing(t *testing.T) {
	store := &memoryStore{}
	client := &fakeCF{action: req.ActionAllow}
	d, err := (Service{CF: client, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if err != nil || !d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if client.got != (cf.Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: input().TraceID}) {
		t.Fatalf("CF request=%#v", client.got)
	}
	if len(store.records) != 1 || store.records[0].AppliedOutcome != req.OutcomeAllowed || store.records[0].UpstreamInvocation != req.UpstreamAttempted {
		t.Fatalf("records=%#v", store.records)
	}
	if string(store.records[0].SubmittedForm.Body) != `{"message":"hello"}` {
		t.Fatalf("capture=%#v", store.records[0].SubmittedForm)
	}
}

func TestMediateBlockNeverMarksUpstreamAttempted(t *testing.T) {
	store := &memoryStore{}
	d, err := (Service{CF: &fakeCF{action: req.ActionBlock}, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if err != nil || d.Allow {
		t.Fatalf("decision=%#v err=%v", d, err)
	}
	if store.records[0].AppliedOutcome != req.OutcomeBlocked || store.records[0].UpstreamInvocation != req.UpstreamNotCalled {
		t.Fatalf("record=%#v", store.records[0])
	}
}

func TestMediateCFErrorIsDegradedAndFailClosed(t *testing.T) {
	store := &memoryStore{}
	cfErr := errors.New("cf unavailable")
	_, err := (Service{CF: &fakeCF{err: cfErr}, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if !errors.Is(err, cfErr) {
		t.Fatalf("error=%v", err)
	}
	if store.records[0].AppliedOutcome != req.OutcomeDegraded || store.records[0].ReturnedDisposition != req.ActionUnspecified {
		t.Fatalf("record=%#v", store.records[0])
	}
}

func TestMediateRejectsDeferredDisposition(t *testing.T) {
	store := &memoryStore{}
	_, err := (Service{CF: &fakeCF{action: req.ActionModify}, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if !errors.Is(err, ErrUnsupportedDisposition) {
		t.Fatalf("error=%v", err)
	}
	if store.records[0].AppliedOutcome != req.OutcomeUnsupported {
		t.Fatalf("record=%#v", store.records[0])
	}
}

func TestMediateDoesNotCallCFWhenInitialAuditWriteFails(t *testing.T) {
	store := &memoryStore{create: errors.New("postgres unavailable")}
	client := &fakeCF{action: req.ActionAllow}
	_, err := (Service{CF: client, Store: store, Capture: CapturePolicy{MaxBytes: 1024}}).Mediate(context.Background(), input())
	if err == nil {
		t.Fatal("expected audit error")
	}
	if client.got != (cf.Request{}) {
		t.Fatalf("CF must not be called: %#v", client.got)
	}
}

func TestCompleteUpstreamMarksRecordCompleted(t *testing.T) {
	store := &memoryStore{records: []req.Record{{UpstreamInvocation: req.UpstreamAttempted}}}
	err := (Service{Store: store}).CompleteUpstream(context.Background(), store.records[0])
	if err != nil || store.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("record=%#v err=%v", store.records[0], err)
	}
}

func TestCaptureRedactsThenTruncatesLocally(t *testing.T) {
	policy := CapturePolicy{MaxBytes: 12, Redactors: []*regexp.Regexp{regexp.MustCompile(`token=[^&]+`)}}
	captured := policy.Capture("application/x-www-form-urlencoded", []byte("token=secret&message=hello"))
	if string(captured.Body) != "[REDACTED]&m" || !captured.Redacted || !captured.Truncated || captured.OriginalBodyBytes != 26 {
		t.Fatalf("captured=%#v", captured)
	}
}
