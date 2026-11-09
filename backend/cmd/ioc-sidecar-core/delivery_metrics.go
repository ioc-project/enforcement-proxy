// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"sync"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
)

// deliveryMetricsGate prevents asynchronous delivery shutdown from calling the
// Envoy C metric API after Envoy has released the configuration callback.
type deliveryMetricsGate struct {
	mu      sync.RWMutex
	active  bool
	metrics auditdelivery.Metrics
}

func newDeliveryMetricsGate(metrics auditdelivery.Metrics) *deliveryMetricsGate {
	return &deliveryMetricsGate{active: true, metrics: metrics}
}

func (g *deliveryMetricsGate) Disable() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = false
}

func (g *deliveryMetricsGate) Dropped(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.Dropped(n)
	}
}

func (g *deliveryMetricsGate) DeliveryFailure() {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.DeliveryFailure()
	}
}

func (g *deliveryMetricsGate) Reachable(value bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		if metrics, ok := g.metrics.(auditdelivery.ReachabilityMetrics); ok {
			metrics.Reachable(value)
		}
	}
}

func (g *deliveryMetricsGate) QueueDepth(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.QueueDepth(n)
	}
}

func (g *deliveryMetricsGate) QueueCapacity(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.QueueCapacity(n)
	}
}
