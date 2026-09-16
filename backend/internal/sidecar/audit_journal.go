package sidecar

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	journalRetryInitial = 100 * time.Millisecond
	journalRetryMaximum = 5 * time.Second
)

type JournalMetrics interface {
	Dropped(int64)
	DeliveryFailure()
	QueueDepth(int64)
}

type noopJournalMetrics struct{}

func (noopJournalMetrics) Dropped(int64)    {}
func (noopJournalMetrics) DeliveryFailure() {}
func (noopJournalMetrics) QueueDepth(int64) {}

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

func DialAuditJournal(ctx context.Context, address string, capacity int, timeout time.Duration, metrics JournalMetrics, tlsConfig JournalTLSConfig, allowInsecureLocal bool) (AuditJournal, error) {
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

func auditJournalCredentials(config JournalTLSConfig, allowInsecureLocal bool) (credentials.TransportCredentials, error) {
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
	go j.run()
	return j
}

func (j *auditJournal) Create(_ context.Context, record req.Record) error {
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
	case codes.PermissionDenied, codes.InvalidArgument, codes.Unauthenticated, codes.Canceled:
		return true
	}
	return false
}

func (j *auditJournal) deliver(record req.Record) {
	backoff := journalRetryInitial
	for {
		requestCtx, cancel := context.WithTimeout(j.ctx, j.timeout)
		_, err := j.client.AppendAuditRecord(requestCtx, &api.AppendAuditRecordRequest{Record: toAuditProto(record)})
		cancel()
		if err == nil || status.Code(err) == codes.AlreadyExists {
			return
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

// toAuditProto and the helpers below duplicate the shape of the canonical
// converters in backend/internal/bff/grpc/audit.go. They live here because
// the sidecar must not import the BFF layer. If the proto schema changes,
// update both sites.
func toAuditProto(record req.Record) *api.AuditRecord {
	out := &api.AuditRecord{AuditRecordId: record.ID, RecordedAt: timestamppb.New(record.RecordedAt), TraceId: record.TraceID, MediationItemId: record.MediationItemID, EpisodeUrn: record.EpisodeURN, MasId: record.MASID, SourceAgentId: record.SourceAgentID, DestinationAgentId: record.DestinationAgentID, Protocol: record.Protocol, Route: record.Route, ItemKind: record.ItemKind, OperatingModel: record.OperatingModel, Extra: record.Extra, SubmittedForm: toCapturedForm(record.SubmittedForm), ReturnedDisposition: toDispositionAction(record.ReturnedDisposition), AppliedOutcome: toAppliedOutcome(record.AppliedOutcome), DispositionReason: record.DispositionReason, DecidingCfIdentity: record.DecidingCFIdentity, DegradationReason: record.DegradationReason, UpstreamInvocation: toUpstreamState(record.UpstreamInvocation)}
	if record.ModifiedForm != nil {
		out.ModifiedForm = toCapturedForm(*record.ModifiedForm)
	}
	for _, form := range record.InjectedForms {
		out.InjectedForms = append(out.InjectedForms, toCapturedForm(form))
	}
	return out
}

func toCapturedForm(form req.CapturedForm) *api.CapturedForm {
	return &api.CapturedForm{ContentType: form.ContentType, Body: form.Body, Truncated: form.Truncated, Redacted: form.Redacted, OriginalBodyBytes: form.OriginalBodyBytes, FabricOriginId: form.FabricOriginID, FabricOriginAttestation: form.FabricOriginAttestation}
}

func toDispositionAction(action req.Action) api.DispositionAction {
	switch action {
	case req.ActionAllow:
		return api.DispositionAction_DISPOSITION_ACTION_ALLOW
	case req.ActionBlock:
		return api.DispositionAction_DISPOSITION_ACTION_BLOCK
	case req.ActionModify:
		return api.DispositionAction_DISPOSITION_ACTION_MODIFY
	case req.ActionInject:
		return api.DispositionAction_DISPOSITION_ACTION_INJECT
	default:
		return api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED
	}
}

func toAppliedOutcome(outcome req.Outcome) api.AppliedOutcome {
	switch outcome {
	case req.OutcomeAllowed:
		return api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED
	case req.OutcomeBlocked:
		return api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED
	case req.OutcomeDegraded:
		return api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED
	case req.OutcomeUnsupported:
		return api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED
	default:
		return api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED
	}
}

func toUpstreamState(state req.UpstreamState) api.UpstreamInvocationState {
	switch state {
	case req.UpstreamNotCalled:
		return api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED
	case req.UpstreamAttempted:
		return api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_ATTEMPTED
	case req.UpstreamCompleted:
		return api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED
	default:
		return api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED
	}
}
