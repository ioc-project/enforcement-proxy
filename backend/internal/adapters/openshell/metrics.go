// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"log/slog"
	"sync/atomic"
)

// Delivery delivery is best effort and never participates in authorization.
// Counters are logged independently of the delivery so a full queue is visible.
type deliveryMetrics struct {
	dropped, failures, depth, capacity atomic.Int64
	reachable                          atomic.Bool
}

func (m *deliveryMetrics) Dropped(n int64) {
	slog.Warn("OpenShell audit records dropped", "stage", "audit.dropped", "total", m.dropped.Add(n))
}
func (m *deliveryMetrics) DeliveryFailure() {
	slog.Warn("OpenShell audit delivery failed", "stage", "audit.delivery_failed", "total", m.failures.Add(1))
}
func (m *deliveryMetrics) Reachable(value bool) { m.reachable.Store(value) }

func (m *deliveryMetrics) QueueDepth(n int64)    { m.depth.Store(n) }
func (m *deliveryMetrics) QueueCapacity(n int64) { m.capacity.Store(n) }
