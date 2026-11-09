// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadiverifier

import (
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
)

type journalMetrics struct{ dropped, failures, depth, capacity atomic.Int64 }

func (m *journalMetrics) Dropped(n int64) {
	m.dropped.Add(n)
	slog.Warn("sender audit records dropped", "count", n)
}
func (m *journalMetrics) DeliveryFailure() {
	m.failures.Add(1)
	slog.Warn("sender audit delivery failed")
}
func (m *journalMetrics) QueueDepth(n int64)    { m.depth.Store(n) }
func (m *journalMetrics) QueueCapacity(n int64) { m.capacity.Store(n) }

func (m *journalMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# TYPE ioc_shadi_audit_dropped_total counter\nioc_shadi_audit_dropped_total %d\n# TYPE ioc_shadi_audit_delivery_failures_total counter\nioc_shadi_audit_delivery_failures_total %d\n# TYPE ioc_shadi_audit_queue_depth gauge\nioc_shadi_audit_queue_depth %d\n# TYPE ioc_shadi_audit_queue_capacity gauge\nioc_shadi_audit_queue_capacity %d\n", m.dropped.Load(), m.failures.Load(), m.depth.Load(), m.capacity.Load())
}
