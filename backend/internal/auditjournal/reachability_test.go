package auditjournal

import (
	"context"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"testing"
	"time"
)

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
