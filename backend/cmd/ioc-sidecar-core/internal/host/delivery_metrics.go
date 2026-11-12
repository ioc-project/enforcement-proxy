// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package host

import (
	"sync"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
)

// DeliveryMetricsGate prevents asynchronous delivery shutdown from calling the
// Envoy C metric API after Envoy has released the configuration callback.
type DeliveryMetricsGate struct {
	mu      sync.RWMutex
	active  bool
	metrics auditdelivery.Metrics
}

func NewDeliveryMetricsGate(metrics auditdelivery.Metrics) *DeliveryMetricsGate {
	return &DeliveryMetricsGate{active: true, metrics: metrics}
}

func (g *DeliveryMetricsGate) Disable() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = false
}

func (g *DeliveryMetricsGate) Dropped(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.Dropped(n)
	}
}

func (g *DeliveryMetricsGate) DeliveryFailure() {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.DeliveryFailure()
	}
}

func (g *DeliveryMetricsGate) Reachable(value bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		if metrics, ok := g.metrics.(auditdelivery.ReachabilityMetrics); ok {
			metrics.Reachable(value)
		}
	}
}

func (g *DeliveryMetricsGate) QueueDepth(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.QueueDepth(n)
	}
}

func (g *DeliveryMetricsGate) QueueCapacity(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.QueueCapacity(n)
	}
}
