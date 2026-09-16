package agentbridge

import (
	"context"
	"errors"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type fakeCF struct {
	action req.Action
	err    error
}

func (f fakeCF) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	return f.action, f.err
}
func (fakeCF) Close() error { return nil }

type memoryStore struct{ records []req.Record }

func (s *memoryStore) Create(_ context.Context, record req.Record) error {
	s.records = append(s.records, record)
	return nil
}

func relayInput() mediation.Input {
	return mediation.Input{Metadata: mediation.Metadata{
		MASID: "openmic-demo", SourceAgentID: "acme/prod/triage", DestinationAgentID: "acme/prod/remediation",
		Protocol: "a2a", Route: "SendMessage", ItemKind: "a2a.message", OperatingModel: "agentbridge", Transport: cf.TransportSLIM,
		Extra: map[string]string{cf.KeySLIMSource: "acme/prod/triage", cf.KeySLIMDestination: "acme/prod/remediation", cf.KeySLIMSessionID: "session-42"},
	}, TraceID: "trace-42", ContentType: "application/json", Body: []byte(`{"action":"restart checkout"}`)}
}

func TestRelayForwardsOnlyAfterAllowAndCompletesAudit(t *testing.T) {
	store := &memoryStore{}
	relay := Relay{Mediation: mediation.Service{CF: fakeCF{action: req.ActionAllow}, Store: store}}
	forwarded := false

	err := relay.Forward(context.Background(), relayInput(), func(context.Context) error { forwarded = true; return nil })
	if err != nil || !forwarded {
		t.Fatalf("err=%v forwarded=%v", err, forwarded)
	}
	if len(store.records) != 1 || store.records[0].AppliedOutcome != req.OutcomeAllowed || store.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("audit=%#v", store.records)
	}
}

func TestRelayBlocksWithoutCallingTheRemoteAgent(t *testing.T) {
	store := &memoryStore{}
	relay := Relay{Mediation: mediation.Service{CF: fakeCF{action: req.ActionBlock}, Store: store}}
	forwarded := false

	err := relay.Forward(context.Background(), relayInput(), func(context.Context) error { forwarded = true; return nil })
	if !errors.Is(err, ErrBlocked) || forwarded {
		t.Fatalf("err=%v forwarded=%v", err, forwarded)
	}
	if len(store.records) != 1 || store.records[0].AppliedOutcome != req.OutcomeBlocked || store.records[0].UpstreamInvocation != req.UpstreamNotCalled {
		t.Fatalf("audit=%#v", store.records)
	}
}

func TestRelayFailsClosedAndRecordsTheCFOutage(t *testing.T) {
	store := &memoryStore{}
	relay := Relay{Mediation: mediation.Service{CF: fakeCF{err: errors.New("unavailable")}, Store: store}}

	err := relay.Forward(context.Background(), relayInput(), func(context.Context) error { t.Fatal("forward must not run"); return nil })
	if err == nil {
		t.Fatal("expected CF error")
	}
	if len(store.records) != 1 || store.records[0].AppliedOutcome != req.OutcomeDegraded || store.records[0].UpstreamInvocation != req.UpstreamNotCalled {
		t.Fatalf("audit=%#v", store.records)
	}
}
