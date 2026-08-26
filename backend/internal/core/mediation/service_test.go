package mediation

import (
	"context"
	"errors"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"testing"
)

type fakeCF struct {
	action req.Action
	err    error
}

func (f fakeCF) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	return f.action, f.err
}
func (f fakeCF) Close() error { return nil }

type memoryStore struct{ records []req.Record }

func (m *memoryStore) Create(_ context.Context, r req.Record) error {
	m.records = append(m.records, r)
	return nil
}

type failingStore struct{}

func (failingStore) Create(context.Context, req.Record) error      { return errors.New("store down") }
func (failingStore) Update(context.Context, req.Record) error      { return errors.New("store down") }
func (failingStore) Get(context.Context, string) (req.Record, error) {
	return req.Record{}, errors.New("store down")
}
func (failingStore) List(context.Context, req.Query) (req.Page, error) {
	return req.Page{}, errors.New("store down")
}
func (failingStore) Filters(context.Context) (req.Filters, error) { return req.Filters{}, errors.New("store down") }
func (m *memoryStore) Update(_ context.Context, r req.Record) error {
	if len(m.records) == 0 {
		m.records = append(m.records, r)
	} else {
		m.records[0] = r
	}
	return nil
}
func (m *memoryStore) Get(context.Context, string) (req.Record, error)   { return req.Record{}, nil }
func (m *memoryStore) List(context.Context, req.Query) (req.Page, error) { return req.Page{}, nil }
func (m *memoryStore) Filters(context.Context) (req.Filters, error)      { return req.Filters{}, nil }
func TestMediateAllowPersistsBeforeForward(t *testing.T) {
	store := &memoryStore{}
	d, err := Service{CF: fakeCF{action: req.ActionAllow}, Store: store, Capture: req.CapturePolicy{MaxBytes: 10}}.Mediate(context.Background(), Input{TraceID: "abc", Body: []byte("body")})
	if err != nil || !d.Allow {
		t.Fatalf("allow: %v %#v", err, d)
	}
	if len(store.records) != 1 || store.records[0].UpstreamInvocation != req.UpstreamAttempted {
		t.Fatalf("unexpected record %#v", store.records)
	}
}
func TestMediateBlocksAndDoesNotInvokeUpstream(t *testing.T) {
	store := &memoryStore{}
	d, err := Service{CF: fakeCF{action: req.ActionBlock}, Store: store}.Mediate(context.Background(), Input{})
	if err != nil || d.Allow || store.records[0].UpstreamInvocation != req.UpstreamNotCalled {
		t.Fatalf("block not recorded: %#v %v", d, err)
	}
}
func TestMediateFailsClosedWhenCFUnavailable(t *testing.T) {
	store := &memoryStore{}
	_, err := Service{CF: fakeCF{err: errors.New("down")}, Store: store}.Mediate(context.Background(), Input{})
	if err == nil || len(store.records) != 1 || store.records[0].AppliedOutcome != req.OutcomeDegraded {
		t.Fatalf("expected persisted fail-closed result: %v %#v", err, store.records)
	}
}

func TestMediateCanUseConfiguredFailOpen(t *testing.T) {
	store := &memoryStore{}
	d, err := Service{CF: fakeCF{err: errors.New("down")}, Store: store, FailurePosture: FailurePostureOpen}.Mediate(context.Background(), Input{})
	if err != nil || !d.Allow || store.records[0].AppliedOutcome != req.OutcomeDegraded {
		t.Fatalf("expected configured degradation allow: %#v %v", d, err)
	}
}
func TestMediateRejectsModifyWithoutDowngrade(t *testing.T) {
	store := &memoryStore{}
	_, err := Service{CF: fakeCF{action: req.ActionModify}, Store: store}.Mediate(context.Background(), Input{})
	if !errors.Is(err, ErrUnsupportedDisposition) || store.records[0].AppliedOutcome != req.OutcomeUnsupported {
		t.Fatalf("expected explicit unsupported result: %v %#v", err, store.records)
	}
}

func TestMediateRejectsInjectWithoutDowngrade(t *testing.T) {
	store := &memoryStore{}
	_, err := Service{CF: fakeCF{action: req.ActionInject}, Store: store}.Mediate(context.Background(), Input{})
	if !errors.Is(err, ErrUnsupportedDisposition) || store.records[0].AppliedOutcome != req.OutcomeUnsupported {
		t.Fatalf("expected explicit unsupported result: %v %#v", err, store.records)
	}
}

func TestMediateRejectsUnspecifiedDispositionWithoutDowngrade(t *testing.T) {
	store := &memoryStore{}
	_, err := Service{CF: fakeCF{action: req.ActionUnspecified}, Store: store}.Mediate(context.Background(), Input{})
	if !errors.Is(err, ErrUnsupportedDisposition) || store.records[0].AppliedOutcome != req.OutcomeUnsupported {
		t.Fatalf("expected explicit unsupported result: %v %#v", err, store.records)
	}
}

func TestMediateAuditPersistenceFailureIsFatalBeforeApplication(t *testing.T) {
	failing := &failingStore{}
	_, err := Service{CF: fakeCF{action: req.ActionAllow}, Store: failing}.Mediate(context.Background(), Input{})
	if err == nil {
		t.Fatal("expected error when audit store fails; got nil")
	}
}
