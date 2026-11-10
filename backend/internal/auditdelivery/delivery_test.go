// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditdelivery

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type deliveryMetrics struct {
	mu       sync.Mutex
	dropped  int64
	failures int64
	depth    int64
	capacity int64
}

func (m *deliveryMetrics) Dropped(n int64)    { m.mu.Lock(); m.dropped += n; m.mu.Unlock() }
func (m *deliveryMetrics) DeliveryFailure()   { m.mu.Lock(); m.failures++; m.mu.Unlock() }
func (m *deliveryMetrics) QueueDepth(n int64) { m.mu.Lock(); m.depth = n; m.mu.Unlock() }
func (m *deliveryMetrics) QueueCapacity(n int64) {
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

func (c blockingAuditClient) AppendAuditRecord(ctx context.Context, _ req.Record) error {
	select {
	case c.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func (c *controlledAuditClient) AppendAuditRecord(ctx context.Context, in req.Record) error {
	c.mu.Lock()
	fail := c.fail
	c.mu.Unlock()
	if fail {
		return status.Error(codes.Unavailable, "CFN unavailable")
	}
	select {
	case c.requests <- in.ID:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func TestAuditDeliveryCreateDoesNotWaitForUnavailableCFN(t *testing.T) {
	client := &controlledAuditClient{fail: true, requests: make(chan string, 1)}
	metrics := &deliveryMetrics{}
	delivery := newTestDelivery(context.Background(), client, 1, time.Second, metrics)
	defer delivery.Close()

	started := time.Now()
	if err := delivery.Create(context.Background(), req.Record{ID: "first"}); err != nil {
		t.Fatalf("Create = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 50*time.Millisecond {
		t.Fatalf("Create blocked for %s", elapsed)
	}
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return metrics.failures > 0 })
}

func TestAuditDeliveryPublishesConfiguredQueueCapacity(t *testing.T) {
	metrics := &deliveryMetrics{}
	delivery := newTestDelivery(context.Background(), &controlledAuditClient{requests: make(chan string, 1)}, 17, time.Second, metrics)
	defer delivery.Close()

	metrics.mu.Lock()
	defer metrics.mu.Unlock()
	if metrics.capacity != 17 {
		t.Fatalf("queue capacity = %d, want 17", metrics.capacity)
	}
}

func TestAuditDeliveryDeliversQueuedRecordAfterCFNRecovers(t *testing.T) {
	client := &controlledAuditClient{fail: true, requests: make(chan string, 1)}
	delivery := newTestDelivery(context.Background(), client, 2, time.Second, &deliveryMetrics{})
	defer delivery.Close()
	if err := delivery.Create(context.Background(), req.Record{ID: "recovered"}); err != nil {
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

func TestAuditDeliveryDropsWhenQueueIsFull(t *testing.T) {
	client := &controlledAuditClient{fail: true, requests: make(chan string, 1)}
	metrics := &deliveryMetrics{}
	delivery := newTestDelivery(context.Background(), client, 1, time.Second, metrics)
	defer delivery.Close()
	_ = delivery.Create(context.Background(), req.Record{ID: "first"})
	_ = delivery.Create(context.Background(), req.Record{ID: "second"})
	_ = delivery.Create(context.Background(), req.Record{ID: "third"})
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return metrics.dropped >= 1 })
}

func TestAuditDeliveryCloseCountsQueuedRecordsAsDropped(t *testing.T) {
	client := &controlledAuditClient{fail: true, requests: make(chan string, 1)}
	metrics := &deliveryMetrics{}
	delivery := newTestDelivery(context.Background(), client, 2, time.Second, metrics)
	_ = delivery.Create(context.Background(), req.Record{ID: "pending"})
	if err := delivery.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	eventually(t, time.Second, func() bool {
		metrics.mu.Lock()
		defer metrics.mu.Unlock()
		return metrics.dropped >= 1 && metrics.depth == 0
	})
}

func TestAuditDeliveryCloseDropsPendingRecordsWithoutWaitingForRPC(t *testing.T) {
	client := blockingAuditClient{started: make(chan struct{}, 2)}
	metrics := &deliveryMetrics{}
	delivery := newTestDelivery(context.Background(), client, 2, time.Second, metrics)
	_ = delivery.Create(context.Background(), req.Record{ID: "in-flight"})
	select {
	case <-client.started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start delivery")
	}
	_ = delivery.Create(context.Background(), req.Record{ID: "queued"})

	started := time.Now()
	if err := delivery.Close(); err != nil {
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
		if !isPermanentError(status.Error(code, "permanent")) {
			t.Errorf("%s must be permanent", code)
		}
	}
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted, codes.Internal, codes.Unknown} {
		if isPermanentError(status.Error(code, "transient")) {
			t.Errorf("%s must retry", code)
		}
	}
}

type reachableMetrics struct {
	deliveryMetrics
	reachable bool
}

func (m *reachableMetrics) Reachable(value bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reachable = value
}
func TestDeliveryReachabilityRequiresAcknowledgedDelivery(t *testing.T) {
	metrics := &reachableMetrics{}
	c := &controlledAuditClient{requests: make(chan string, 2)}
	delivery := newTestDelivery(context.Background(), c, 2, time.Second, metrics)
	defer delivery.Close()
	_ = delivery.Create(context.Background(), req.Record{ID: "one"})
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return metrics.reachable })
	c.mu.Lock()
	c.fail = true
	c.mu.Unlock()
	_ = delivery.Create(context.Background(), req.Record{ID: "two"})
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return !metrics.reachable })
}

type permanentClient struct{ calls atomic.Int32 }

func (c *permanentClient) AppendAuditRecord(context.Context, req.Record) error {
	c.calls.Add(1)
	return status.Error(codes.InvalidArgument, "invalid record")
}
func TestPermanentErrorDropsAndAdvancesQueue(t *testing.T) {
	c := &permanentClient{}
	m := &deliveryMetrics{}
	j, err := New(context.Background(), c, 2, time.Second, m)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	_ = j.Create(context.Background(), req.Record{ID: "one"})
	_ = j.Create(context.Background(), req.Record{ID: "two"})
	eventually(t, time.Second, func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.dropped == 2 })
	if c.calls.Load() != 2 {
		t.Fatal("permanent failure held queue")
	}
}

func newTestDelivery(ctx context.Context, client interface {
	AppendAuditRecord(context.Context, req.Record) error
}, capacity int, timeout time.Duration, metrics Metrics) Delivery {
	d, err := New(ctx, client, capacity, timeout, metrics)
	if err != nil {
		panic(err)
	}
	return d
}

func TestReachabilityStartsFalseAndResetsOnClose(t *testing.T) {
	metrics := &reachableMetrics{reachable: true}
	c := &controlledAuditClient{requests: make(chan string, 1)}
	j := newTestDelivery(context.Background(), c, 2, time.Second, metrics)
	metrics.mu.Lock()
	reachable := metrics.reachable
	metrics.mu.Unlock()
	if reachable {
		t.Error("configuration inherited reachability without a receipt")
	}
	_ = j.Create(context.Background(), req.Record{ID: "one"})
	eventually(t, time.Second, func() bool { metrics.mu.Lock(); defer metrics.mu.Unlock(); return metrics.reachable })
	_ = j.Close()
	metrics.mu.Lock()
	defer metrics.mu.Unlock()
	if metrics.reachable {
		t.Error("closed delivery remained reachable")
	}
}

func TestOversizedRecordDropsBeforeQueueDelivery(t *testing.T) {
	c := &controlledAuditClient{requests: make(chan string, 1)}
	m := &deliveryMetrics{}
	j := newTestDelivery(context.Background(), c, 2, time.Second, m)
	defer j.Close()
	_ = j.Create(context.Background(), req.Record{ID: "oversized", Extra: map[string]string{"large": strings.Repeat("x", 4<<20)}})
	m.mu.Lock()
	dropped := m.dropped
	m.mu.Unlock()
	if dropped != 1 {
		t.Fatalf("oversized record was not dropped before enqueue: %d", dropped)
	}
	select {
	case <-c.requests:
		t.Fatal("oversized request reached client")
	default:
	}
}
