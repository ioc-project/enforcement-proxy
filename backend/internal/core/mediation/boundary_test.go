package mediation

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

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
	b, _ := NewBoundary(p, time.Second, 200*time.Millisecond, 200*time.Millisecond, 1)
	in := Input{Metadata: Metadata{MASID: "m", SourceAgentID: "s", DestinationAgentID: "d", Transport: cf.TransportHTTP, ItemKind: cf.ItemKindToolCall}, Body: []byte(`{}`)}
	d, _ := b.Mediate(context.Background(), Service{CF: c, Store: &memoryStore{}}, in, activity.Snapshot{MASID: "m", Source: "s", Destination: "d", Body: in.Body}, "")
	if d.Record.BoundaryEvidence["export_outcome"] != "accepted" {
		t.Fatalf("CF failure misclassified as export failure: %+v", d.Record)
	}
}
func (*boundaryCF) Close() error { return nil }

func TestBoundaryPublishesBeforeReferenceOnlyDecision(t *testing.T) {
	calls := []string{}
	publisher := &boundaryPublisher{calls: &calls}
	client := &boundaryCF{calls: &calls}
	s := Service{CF: client, Store: &memoryStore{}}
	in := Input{Metadata: Metadata{MASID: "m", SourceAgentID: "s", DestinationAgentID: "d", Transport: cf.TransportHTTP, ItemKind: cf.ItemKindToolCall}, Body: []byte(`{"ask":"hello"}`), ContentType: "application/json"}
	boundary, err := NewBoundary(publisher, time.Second, 200*time.Millisecond, 200*time.Millisecond, 2)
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
		posture FailurePosture
		allow   bool
	}{
		{"closed outage", activity.ErrUnavailable, FailClosed, false}, {"open outage", activity.ErrUnavailable, FailOpen, true},
		{"open invalid", activity.ErrInvalidEvidence, FailOpen, false}, {"open canceled", context.Canceled, FailOpen, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := []string{}
			p := &boundaryPublisher{calls: &calls, err: tc.err}
			c := &boundaryCF{calls: &calls}
			b, _ := NewBoundary(p, time.Second, 200*time.Millisecond, 200*time.Millisecond, 1)
			in := Input{Metadata: Metadata{MASID: "m", SourceAgentID: "s", DestinationAgentID: "d"}, Body: []byte(`{}`)}
			decision, err := b.Mediate(context.Background(), Service{CF: c, Store: &memoryStore{}, FailurePosture: tc.posture}, in, activity.Snapshot{MASID: "m", Source: "s", Destination: "d", Body: in.Body}, "")
			if decision.Allow != tc.allow || !reflect.DeepEqual(calls, []string{"export"}) || (err == nil) != tc.allow || decision.Record.UpstreamInvocation == req.UpstreamCompleted {
				t.Fatalf("decision=%+v calls=%v err=%v", decision, calls, err)
			}
		})
	}
}

func TestBoundaryRejectsTruncatedOrDifferentSnapshot(t *testing.T) {
	calls := []string{}
	p := &boundaryPublisher{calls: &calls}
	b, _ := NewBoundary(p, time.Second, 200*time.Millisecond, 200*time.Millisecond, 1)
	in := Input{Metadata: Metadata{MASID: "m", SourceAgentID: "s", DestinationAgentID: "d"}, SpanID: "2222222222222222", Body: []byte(`{}`), BodyTruncated: true}
	d, err := b.Mediate(context.Background(), Service{Store: &memoryStore{}, FailurePosture: FailOpen}, in, activity.Snapshot{MASID: "m", Source: "s", Destination: "other", Body: in.Body}, "")
	if !errors.Is(err, ErrInvalidInput) || d.Allow || len(calls) != 0 || d.Record.SpanID != "" {
		t.Fatalf("invalid snapshot admitted: %+v %v", d, err)
	}
}
