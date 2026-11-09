// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditjournal

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

const (
	journalRetryInitial = 100 * time.Millisecond
	journalRetryMaximum = 5 * time.Second
)

type JournalMetrics interface {
	Dropped(int64)
	DeliveryFailure()
	QueueDepth(int64)
	QueueCapacity(int64)
}

// Optional capability for proxy-local qualification. True requires an actual
// acknowledged append from this configuration, not merely a lazy gRPC dial.
type ReachabilityMetrics interface{ Reachable(bool) }

type noopJournalMetrics struct{}

func (noopJournalMetrics) Dropped(int64)       {}
func (noopJournalMetrics) DeliveryFailure()    {}
func (noopJournalMetrics) QueueDepth(int64)    {}
func (noopJournalMetrics) QueueCapacity(int64) {}

// AuditJournal is the sidecar's proxy-owned path to the controller journal.
// Create only enqueues a final record: controller availability never gates the
// enforcement path.
type AuditJournal interface {
	req.Writer
	Close() error
}

type auditJournal struct {
	client     api.AuditServiceClient
	closeConn  func() error
	queue      chan req.Record
	timeout    time.Duration
	metrics    JournalMetrics
	cancel     context.CancelFunc
	done       chan struct{}
	queueDepth atomic.Int64
	closed     bool
	closedMu   sync.Mutex
	// ctx is stored so deliver() can use it for per-RPC timeouts after the
	// journal is constructed. All other callers pass their own context.
	ctx context.Context //nolint:containedctx
}

func DialAuditJournal(ctx context.Context, address string, capacity int, timeout time.Duration, metrics JournalMetrics, tlsConfig auditmtls.ClientConfig, allowInsecureLocal bool) (AuditJournal, error) {
	if address == "" {
		return nil, fmt.Errorf("sidecar audit journal: address is required")
	}
	if capacity <= 0 || timeout <= 0 {
		return nil, fmt.Errorf("sidecar audit journal: positive capacity and timeout are required")
	}
	if metrics == nil {
		return nil, fmt.Errorf("sidecar audit journal: metrics is required")
	}
	transportCredentials, err := auditJournalCredentials(tlsConfig, allowInsecureLocal)
	if err != nil {
		return nil, err
	}
	// Do not use WithBlock: the queue absorbs controller outages and the worker
	// retries delivery without rejecting sidecar configuration.
	conn, err := grpc.DialContext(ctx, address, grpc.WithTransportCredentials(transportCredentials)) //nolint:staticcheck
	if err != nil {
		return nil, fmt.Errorf("sidecar audit journal: dial: %w", err)
	}
	journal := newAsyncAuditJournal(ctx, api.NewAuditServiceClient(conn), capacity, timeout, metrics)
	journal.closeConn = conn.Close
	return journal, nil
}

func auditJournalCredentials(config auditmtls.ClientConfig, allowInsecureLocal bool) (credentials.TransportCredentials, error) {
	if allowInsecureLocal {
		return insecure.NewCredentials(), nil
	}
	credentials, err := auditmtls.ClientCredentials(config.CAFile, config.CertFile, config.KeyFile, config.ServerName)
	if err != nil {
		return nil, fmt.Errorf("sidecar audit journal: mTLS: %w", err)
	}
	return credentials, nil
}

func newAsyncAuditJournal(ctx context.Context, client api.AuditServiceClient, capacity int, timeout time.Duration, metrics JournalMetrics) *auditJournal {
	ctx, cancel := context.WithCancel(ctx)
	j := &auditJournal{client: client, queue: make(chan req.Record, capacity), timeout: timeout, metrics: metrics, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	metrics.QueueCapacity(int64(capacity))
	go j.run()
	return j
}

func (j *auditJournal) Create(_ context.Context, record req.Record) error {
	// Drop locally before a permanent transport-size rejection can hold the worker.
	if proto.Size(&api.AppendAuditRecordRequest{Record: auditcodec.ToProto(record)}) > cf.MaxAuditRequestBytes {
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

func (j *auditJournal) run() {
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

func isPermanentJournalError(err error) bool {
	switch status.Code(err) {
	case codes.PermissionDenied, codes.InvalidArgument, codes.Unauthenticated, codes.Canceled, codes.Unimplemented, codes.FailedPrecondition:
		return true
	}
	return false
}

func (j *auditJournal) deliver(record req.Record) {
	backoff := journalRetryInitial
	for {
		requestCtx, cancel := context.WithTimeout(j.ctx, j.timeout)
		receipt, err := j.client.AppendAuditRecord(requestCtx, &api.AppendAuditRecordRequest{Record: auditcodec.ToProto(record)})
		cancel()
		if err == nil && (receipt.GetAuditRecordId() == "" || receipt.GetAuditRecordId() != record.ID) {
			err = status.Error(codes.Unknown, "journal receipt ID mismatch")
		}
		if err == nil || status.Code(err) == codes.AlreadyExists {
			if metrics, ok := j.metrics.(ReachabilityMetrics); ok {
				metrics.Reachable(true)
			}
			return
		}
		if metrics, ok := j.metrics.(ReachabilityMetrics); ok {
			metrics.Reachable(false)
		}
		j.metrics.DeliveryFailure()
		if isPermanentJournalError(err) {
			j.metrics.Dropped(1)
			return
		}
		if !waitForRetry(j.ctx, backoff) {
			j.metrics.Dropped(1)
			return
		}
		backoff *= 2
		if backoff > journalRetryMaximum {
			backoff = journalRetryMaximum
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

func (j *auditJournal) Close() error {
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
			j.queueDepth.Store(0)
			j.metrics.QueueDepth(0)
			if j.closeConn != nil {
				return j.closeConn()
			}
			return nil
		}
	}
}
