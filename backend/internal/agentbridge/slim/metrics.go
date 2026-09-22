//go:build slim

package slim

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// Fixed-label process metrics; no message content, identities or trace IDs.
type journalMetrics struct {
	dropped  atomic.Int64
	failures atomic.Int64
	depth    atomic.Int64
	capacity atomic.Int64
}

func (m *journalMetrics) Dropped(n int64) {
	m.dropped.Add(n)
	slog.Warn("audit journal records dropped", "count", n)
}
func (m *journalMetrics) DeliveryFailure() {
	m.failures.Add(1)
	slog.Warn("audit journal delivery failed")
}
func (m *journalMetrics) QueueDepth(n int64)    { m.depth.Store(n) }
func (m *journalMetrics) QueueCapacity(n int64) { m.capacity.Store(n) }

func (m *journalMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/metrics" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# TYPE ioc_agentbridge_audit_journal_dropped_total counter\nioc_agentbridge_audit_journal_dropped_total %d\n# TYPE ioc_agentbridge_audit_journal_delivery_failures_total counter\nioc_agentbridge_audit_journal_delivery_failures_total %d\n# TYPE ioc_agentbridge_audit_journal_queue_depth gauge\nioc_agentbridge_audit_journal_queue_depth %d\n# TYPE ioc_agentbridge_audit_journal_queue_capacity gauge\nioc_agentbridge_audit_journal_queue_capacity %d\n", m.dropped.Load(), m.failures.Load(), m.depth.Load(), m.capacity.Load())
}

// Bind before starting the relay. Both listeners stop on cancellation or failure.
func withMetrics(ctx context.Context, address string, metrics *journalMetrics, run func(context.Context) error) error {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen for AgentBridge metrics: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	server := &http.Server{Handler: metrics, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		done <- err
		cancel()
	}()
	runErr := run(ctx)
	// Close also releases idle clients and cannot hold native shutdown indefinitely.
	closeErr := server.Close()
	return errors.Join(runErr, closeErr, <-done)
}
