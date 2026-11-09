// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditjournal

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type journalMetrics struct {
	mu       sync.Mutex
	dropped  int64
	failures int64
	depth    int64
	capacity int64
}

func (m *journalMetrics) Dropped(n int64)    { m.mu.Lock(); m.dropped += n; m.mu.Unlock() }
func (m *journalMetrics) DeliveryFailure()   { m.mu.Lock(); m.failures++; m.mu.Unlock() }
func (m *journalMetrics) QueueDepth(n int64) { m.mu.Lock(); m.depth = n; m.mu.Unlock() }
func (m *journalMetrics) QueueCapacity(n int64) {
	m.mu.Lock()
	m.capacity = n
	m.mu.Unlock()
}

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

func TestAuditJournalPublishesConfiguredQueueCapacity(t *testing.T) {
	metrics := &journalMetrics{}
	journal := newAsyncAuditJournal(context.Background(), &controlledAuditClient{requests: make(chan string, 1)}, 17, time.Second, metrics)
	defer journal.Close()

	metrics.mu.Lock()
	defer metrics.mu.Unlock()
	if metrics.capacity != 17 {
		t.Fatalf("queue capacity = %d, want 17", metrics.capacity)
	}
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
	creds, err := auditJournalCredentials(auditmtls.ClientConfig{}, true)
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
	_, err := auditJournalCredentials(auditmtls.ClientConfig{CAFile: "/nonexistent/ca.pem", CertFile: "/nonexistent/cert.pem", KeyFile: "/nonexistent/key.pem", ServerName: "journal.internal"}, false)
	if err == nil {
		t.Fatal("auditJournalCredentials = nil, want error for missing cert files")
	}
}

func TestDialAuditJournalAcceptsComposeServiceAddressInInsecureMode(t *testing.T) {
	ctx := context.Background()
	j, err := DialAuditJournal(ctx, "mediation-core:8081", 1, time.Second, &journalMetrics{}, auditmtls.ClientConfig{}, true)
	if err != nil {
		t.Fatalf("DialAuditJournal = %v, want nil for Compose service address", err)
	}
	_ = j.Close()
}

func TestDialAuditJournalAcceptsLoopbackAddressInInsecureMode(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j, err := DialAuditJournal(ctx, "127.0.0.1:0", 1, time.Second, &journalMetrics{}, auditmtls.ClientConfig{}, true)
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

func TestPermanentCFNAuditErrorsDoNotHoldQueue(t *testing.T) {
	for _, code := range []codes.Code{codes.InvalidArgument, codes.PermissionDenied, codes.Unauthenticated, codes.Canceled, codes.Unimplemented, codes.FailedPrecondition} {
		if !isPermanentJournalError(status.Error(code, "permanent")) {
			t.Errorf("%s must be permanent", code)
		}
	}
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted, codes.Internal, codes.Unknown} {
		if isPermanentJournalError(status.Error(code, "transient")) {
			t.Errorf("%s must retry", code)
		}
	}
}

type reachableMetrics struct {
	journalMetrics
	reachable bool
}

func (m *reachableMetrics) Reachable(value bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reachable = value
}
func TestJournalReachabilityRequiresAcknowledgedDelivery(t *testing.T) {
	metrics := &reachableMetrics{}
	c := &controlledAuditClient{requests: make(chan string, 2)}
	journal := newAsyncAuditJournal(context.Background(), c, 2, time.Second, metrics)
	defer journal.Close()
	_ = journal.Create(context.Background(), req.Record{ID: "one"})
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return metrics.reachable })
	c.mu.Lock()
	c.fail = true
	c.mu.Unlock()
	_ = journal.Create(context.Background(), req.Record{ID: "two"})
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return !metrics.reachable })
}

type receiptClient struct {
	api.AuditServiceClient
	calls atomic.Int32
}

func (c *receiptClient) AppendAuditRecord(_ context.Context, in *api.AppendAuditRecordRequest, _ ...grpc.CallOption) (*api.AppendAuditRecordResponse, error) {
	n := c.calls.Add(1)
	id := in.Record.AuditRecordId
	if n == 1 {
		id = "wrong"
	}
	return &api.AppendAuditRecordResponse{AuditRecordId: id}, nil
}
func TestJournalRetriesMismatchedReceipt(t *testing.T) {
	c := &receiptClient{}
	metrics := &journalMetrics{}
	j := newAsyncAuditJournal(context.Background(), c, 2, time.Second, metrics)
	defer j.Close()
	_ = j.Create(context.Background(), req.Record{ID: "one"})
	eventually(t, time.Second, func() bool { return c.calls.Load() >= 2 })
}
func TestJournalDropsOversizedRequestBeforeTransport(t *testing.T) {
	c := &receiptClient{}
	m := &journalMetrics{}
	j := newAsyncAuditJournal(context.Background(), c, 2, time.Second, m)
	defer j.Close()
	_ = j.Create(context.Background(), req.Record{ID: "oversized", Extra: map[string]string{"large": strings.Repeat("x", 4<<20)}})
	eventually(t, time.Second, func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.dropped == 1 })
	if c.calls.Load() != 0 {
		t.Fatal("oversized request reached transport")
	}
}
