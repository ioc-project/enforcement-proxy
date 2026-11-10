// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditdelivery

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	cfapi "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

const (
	retryInitial = 100 * time.Millisecond
	retryMaximum = 5 * time.Second
)

type Metrics interface {
	Dropped(int64)
	DeliveryFailure()
	QueueDepth(int64)
	QueueCapacity(int64)
}

// Optional capability for proxy-local qualification. True requires an actual
// acknowledged append from this configuration, not merely a lazy gRPC dial.
type ReachabilityMetrics interface{ Reachable(bool) }

// Delivery delivers records directly to CFN from a bounded memory queue.
// Create only enqueues a final record: CFN availability never gates the
// enforcement path.
type Delivery interface {
	req.Writer
	Close() error
}

type delivery struct {
	client     cf.AuditClient
	queue      chan req.Record
	timeout    time.Duration
	metrics    Metrics
	cancel     context.CancelFunc
	done       chan struct{}
	queueDepth atomic.Int64
	closed     bool
	closedMu   sync.Mutex
	// ctx is stored so deliver() can use it for per-RPC timeouts after the
	// delivery is constructed. All other callers pass their own context.
	ctx context.Context //nolint:containedctx
}

// New shares the runtime's authenticated CF client; it owns only its worker and queue.
func New(ctx context.Context, client cf.AuditClient, capacity int, timeout time.Duration, metrics Metrics) (Delivery, error) {
	if client == nil || capacity <= 0 || timeout <= 0 || metrics == nil {
		return nil, fmt.Errorf("CFN audit delivery: client, positive capacity and timeout, and metrics are required")
	}
	ctx, cancel := context.WithCancel(ctx)
	j := &delivery{client: client, queue: make(chan req.Record, capacity), timeout: timeout, metrics: metrics, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	metrics.QueueCapacity(int64(capacity))
	if reachable, ok := metrics.(ReachabilityMetrics); ok {
		reachable.Reachable(false)
	}
	go j.run()
	return j, nil
}

func (j *delivery) Create(_ context.Context, record req.Record) error {
	// Reject permanently oversized records before retaining them in the queue.
	if proto.Size(&cfapi.AppendAuditRecordRequest{Record: auditcodec.ToProto(record)}) > cf.MaxAuditRequestBytes {
		j.metrics.Dropped(1)
		return nil
	}
	j.closedMu.Lock()
	if j.closed {
		j.closedMu.Unlock()
		j.metrics.Dropped(1)
		return nil
	}
	select {
	case j.queue <- record:
		depth := j.queueDepth.Add(1)
		j.metrics.QueueDepth(depth)
		j.closedMu.Unlock()
	default:
		j.closedMu.Unlock()
		j.metrics.Dropped(1)
	}
	return nil
}

func (j *delivery) run() {
	defer close(j.done)
	for {
		select {
		case <-j.ctx.Done():
			return
		case record := <-j.queue:
			j.closedMu.Lock()
			depth := j.queueDepth.Add(-1)
			j.metrics.QueueDepth(depth)
			closed := j.closed
			j.closedMu.Unlock()
			if closed {
				j.metrics.Dropped(1)
				continue
			}
			j.deliver(record)
		}
	}
}

// IsPermanentError reports whether retrying the CF audit append cannot recover the request.
func IsPermanentError(err error) bool {
	switch status.Code(err) {
	case codes.PermissionDenied, codes.InvalidArgument, codes.Unauthenticated, codes.Canceled, codes.Unimplemented, codes.FailedPrecondition:
		return true
	}
	return false
}

func (j *delivery) deliver(record req.Record) {
	backoff := retryInitial
	for {
		requestCtx, cancel := context.WithTimeout(j.ctx, j.timeout)
		err := j.client.AppendAuditRecord(requestCtx, record)
		cancel()
		if err == nil {
			if metrics, ok := j.metrics.(ReachabilityMetrics); ok {
				metrics.Reachable(true)
			}
			return
		}
		if metrics, ok := j.metrics.(ReachabilityMetrics); ok {
			metrics.Reachable(false)
		}
		j.metrics.DeliveryFailure()
		if IsPermanentError(err) {
			slog.WarnContext(j.ctx, "CFN audit record dropped", "audit_record_id", record.ID, "error_code", status.Code(err).String(), "reason", permanentReason(err))
			j.metrics.Dropped(1)
			return
		}
		if !waitForRetry(j.ctx, backoff) {
			j.metrics.Dropped(1)
			return
		}
		backoff *= 2
		if backoff > retryMaximum {
			backoff = retryMaximum
		}
	}
}

func waitForRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (j *delivery) Close() error {
	j.closedMu.Lock()
	if j.closed {
		j.closedMu.Unlock()
		return nil
	}
	j.closed = true
	j.closedMu.Unlock()

	j.cancel()
	<-j.done // wait for run() to exit before touching the queue

	var dropped int64
	for {
		select {
		case <-j.queue:
			dropped++
		default:
			if dropped > 0 {
				j.metrics.Dropped(dropped)
			}
			if reachable, ok := j.metrics.(ReachabilityMetrics); ok {
				reachable.Reachable(false)
			}
			j.queueDepth.Store(0)
			j.metrics.QueueDepth(0)

			return nil
		}
	}
}

func permanentReason(err error) string {
	if status.Code(err) == codes.Unimplemented {
		return "unsupported_cfn_audit_contract"
	}
	return "permanent_delivery_failure"
}
