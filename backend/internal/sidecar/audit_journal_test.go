package sidecar

import (
	"context"
	"sync"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestToAuditProtoPreservesFinalRecord(t *testing.T) {
	recordedAt := time.Date(2026, time.September, 8, 12, 0, 0, 0, time.UTC)
	record := req.Record{ID: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: recordedAt, TraceID: "trace", Extra: map[string]string{"ioc.transport": "slim", "ioc.slim.source": "acme/prod/triage"}, SubmittedForm: req.CapturedForm{Body: []byte("submitted"), OriginalBodyBytes: 9}, ReturnedDisposition: req.ActionInject, AppliedOutcome: req.OutcomeAllowed, UpstreamInvocation: req.UpstreamCompleted, InjectedForms: []req.CapturedForm{{Body: []byte("first"), OriginalBodyBytes: 5, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}, {Body: []byte("second"), OriginalBodyBytes: 6, FabricOriginID: "cf", FabricOriginAttestation: "attestation"}}}

	got := toAuditProto(record)
	if got.GetAuditRecordId() != record.ID || !got.GetRecordedAt().AsTime().Equal(recordedAt) || got.GetReturnedDisposition() != api.DispositionAction_DISPOSITION_ACTION_INJECT || got.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED {
		t.Fatalf("record = %#v", got)
	}
	if len(got.GetInjectedForms()) != 2 || string(got.GetInjectedForms()[1].GetBody()) != "second" || got.GetInjectedForms()[0].GetFabricOriginId() != "cf" {
		t.Fatalf("injected forms = %#v", got.GetInjectedForms())
	}
	if got.GetExtra()["ioc.transport"] != "slim" || got.GetExtra()["ioc.slim.source"] != "acme/prod/triage" {
		t.Fatalf("extra = %#v", got.GetExtra())
	}
}

type journalMetrics struct {
	mu       sync.Mutex
	dropped  int64
	failures int64
	depth    int64
}

func (m *journalMetrics) Dropped(n int64)    { m.mu.Lock(); m.dropped += n; m.mu.Unlock() }
func (m *journalMetrics) DeliveryFailure()   { m.mu.Lock(); m.failures++; m.mu.Unlock() }
func (m *journalMetrics) QueueDepth(n int64) { m.mu.Lock(); m.depth = n; m.mu.Unlock() }

type controlledAuditClient struct {
	mu       sync.Mutex
	fail     bool
	requests chan string
}

type blockingAuditClient struct {
	started chan struct{}
}

func (c blockingAuditClient) AppendAuditRecord(ctx context.Context, _ *api.AppendAuditRecordRequest, _ ...grpc.CallOption) (*api.AppendAuditRecordResponse, error) {
	select {
	case c.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}
func (blockingAuditClient) ListAuditRecords(context.Context, *api.ListAuditRecordsRequest, ...grpc.CallOption) (*api.AuditRecordPage, error) {
	return nil, nil
}
func (blockingAuditClient) GetAuditRecord(context.Context, *api.GetAuditRecordRequest, ...grpc.CallOption) (*api.AuditRecord, error) {
	return nil, nil
}
func (blockingAuditClient) ListAuditFilters(context.Context, *api.ListAuditFiltersRequest, ...grpc.CallOption) (*api.AuditFilters, error) {
	return nil, nil
}

func (c *controlledAuditClient) AppendAuditRecord(ctx context.Context, in *api.AppendAuditRecordRequest, _ ...grpc.CallOption) (*api.AppendAuditRecordResponse, error) {
	c.mu.Lock()
	fail := c.fail
	c.mu.Unlock()
	if fail {
		return nil, status.Error(codes.Unavailable, "controller unavailable")
	}
	select {
	case c.requests <- in.GetRecord().GetAuditRecordId():
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &api.AppendAuditRecordResponse{AuditRecordId: in.GetRecord().GetAuditRecordId()}, nil
}
func (*controlledAuditClient) ListAuditRecords(context.Context, *api.ListAuditRecordsRequest, ...grpc.CallOption) (*api.AuditRecordPage, error) {
	return nil, nil
}
func (*controlledAuditClient) GetAuditRecord(context.Context, *api.GetAuditRecordRequest, ...grpc.CallOption) (*api.AuditRecord, error) {
	return nil, nil
}
func (*controlledAuditClient) ListAuditFilters(context.Context, *api.ListAuditFiltersRequest, ...grpc.CallOption) (*api.AuditFilters, error) {
	return nil, nil
}

func TestAuditJournalCreateDoesNotWaitForUnavailableController(t *testing.T) {
	client := &controlledAuditClient{fail: true, requests: make(chan string, 1)}
	metrics := &journalMetrics{}
	journal := newAsyncAuditJournal(context.Background(), client, 1, time.Second, metrics)
	defer journal.Close()

	started := time.Now()
	if err := journal.Create(context.Background(), req.Record{ID: "first"}); err != nil {
		t.Fatalf("Create = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 50*time.Millisecond {
		t.Fatalf("Create blocked for %s", elapsed)
	}
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return metrics.failures > 0 })
}

func TestAuditJournalDeliversQueuedRecordAfterControllerRecovers(t *testing.T) {
	client := &controlledAuditClient{fail: true, requests: make(chan string, 1)}
	journal := newAsyncAuditJournal(context.Background(), client, 2, time.Second, &journalMetrics{})
	defer journal.Close()
	if err := journal.Create(context.Background(), req.Record{ID: "recovered"}); err != nil {
		t.Fatalf("Create = %v", err)
	}
	client.mu.Lock()
	client.fail = false
	client.mu.Unlock()
	select {
	case id := <-client.requests:
		if id != "recovered" {
			t.Fatalf("delivered %q", id)
		}
	case <-time.After(time.Second):
		t.Fatal("queued record was not delivered after recovery")
	}
}

func TestAuditJournalDropsWhenQueueIsFull(t *testing.T) {
	client := &controlledAuditClient{fail: true, requests: make(chan string, 1)}
	metrics := &journalMetrics{}
	journal := newAsyncAuditJournal(context.Background(), client, 1, time.Second, metrics)
	defer journal.Close()
	_ = journal.Create(context.Background(), req.Record{ID: "first"})
	_ = journal.Create(context.Background(), req.Record{ID: "second"})
	_ = journal.Create(context.Background(), req.Record{ID: "third"})
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return metrics.dropped >= 1 })
}

func TestAuditJournalCloseCountsQueuedRecordsAsDropped(t *testing.T) {
	client := &controlledAuditClient{fail: true, requests: make(chan string, 1)}
	metrics := &journalMetrics{}
	journal := newAsyncAuditJournal(context.Background(), client, 2, time.Second, metrics)
	_ = journal.Create(context.Background(), req.Record{ID: "pending"})
	if err := journal.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	eventually(t, time.Second, func() bool {
		metrics.mu.Lock()
		defer metrics.mu.Unlock()
		return metrics.dropped >= 1 && metrics.depth == 0
	})
}

func TestAuditJournalCloseDropsPendingRecordsWithoutWaitingForRPC(t *testing.T) {
	client := blockingAuditClient{started: make(chan struct{}, 2)}
	metrics := &journalMetrics{}
	journal := newAsyncAuditJournal(context.Background(), client, 2, time.Second, metrics)
	_ = journal.Create(context.Background(), req.Record{ID: "in-flight"})
	select {
	case <-client.started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start delivery")
	}
	_ = journal.Create(context.Background(), req.Record{ID: "queued"})

	started := time.Now()
	if err := journal.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("Close blocked for %s while a queued RPC was unavailable", elapsed)
	}
	metrics.mu.Lock()
	defer metrics.mu.Unlock()
	if metrics.dropped != 2 || metrics.depth != 0 {
		t.Fatalf("dropped=%d depth=%d, want both undelivered records counted and an empty queue", metrics.dropped, metrics.depth)
	}
}

func TestAuditJournalCredentialsInsecureLocalReturnsInsecureTransport(t *testing.T) {
	creds, err := auditJournalCredentials(JournalTLSConfig{}, true)
	if err != nil {
		t.Fatalf("auditJournalCredentials = %v, want nil", err)
	}
	if creds == nil {
		t.Fatal("auditJournalCredentials returned nil credentials")
	}
	if info := creds.Info(); info.SecurityProtocol != "insecure" {
		t.Fatalf("SecurityProtocol = %q, want %q", info.SecurityProtocol, "insecure")
	}
}

func TestAuditJournalCredentialsMTLSReturnsErrorOnMissingFiles(t *testing.T) {
	_, err := auditJournalCredentials(JournalTLSConfig{CAFile: "/nonexistent/ca.pem", CertFile: "/nonexistent/cert.pem", KeyFile: "/nonexistent/key.pem", ServerName: "journal.internal"}, false)
	if err == nil {
		t.Fatal("auditJournalCredentials = nil, want error for missing cert files")
	}
}

func TestDialAuditJournalAcceptsComposeServiceAddressInInsecureMode(t *testing.T) {
	ctx := context.Background()
	j, err := DialAuditJournal(ctx, "controller:8081", 1, time.Second, &journalMetrics{}, JournalTLSConfig{}, true)
	if err != nil {
		t.Fatalf("DialAuditJournal = %v, want nil for Compose service address", err)
	}
	_ = j.Close()
}

func TestDialAuditJournalAcceptsLoopbackAddressInInsecureMode(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j, err := DialAuditJournal(ctx, "127.0.0.1:0", 1, time.Second, &journalMetrics{}, JournalTLSConfig{}, true)
	if err != nil {
		t.Fatalf("DialAuditJournal = %v, want nil for loopback address in insecure mode", err)
	}
	_ = j.Close()
}

func eventually(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition was not met")
}
