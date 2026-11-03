package openshellmiddleware

import (
	"log/slog"
	"sync/atomic"
)

// Journal delivery is best effort and never participates in authorization.
// Counters are logged independently of the journal so a full queue is visible.
type journalMetrics struct {
	dropped, failures, depth, capacity atomic.Int64
}

func (m *journalMetrics) Dropped(n int64) {
	slog.Warn("OpenShell audit records dropped", "stage", "audit.dropped", "total", m.dropped.Add(n))
}
func (m *journalMetrics) DeliveryFailure() {
	slog.Warn("OpenShell audit delivery failed", "stage", "audit.delivery_failed", "total", m.failures.Add(1))
}
func (m *journalMetrics) QueueDepth(n int64)    { m.depth.Store(n) }
func (m *journalMetrics) QueueCapacity(n int64) { m.capacity.Store(n) }
