// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"sync"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditjournal"
)

// journalMetricsGate prevents asynchronous journal shutdown from calling the
// Envoy C metric API after Envoy has released the configuration callback.
type journalMetricsGate struct {
	mu      sync.RWMutex
	active  bool
	metrics auditjournal.JournalMetrics
}

func newJournalMetricsGate(metrics auditjournal.JournalMetrics) *journalMetricsGate {
	return &journalMetricsGate{active: true, metrics: metrics}
}

func (g *journalMetricsGate) Disable() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = false
}

func (g *journalMetricsGate) Dropped(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.Dropped(n)
	}
}

func (g *journalMetricsGate) DeliveryFailure() {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.DeliveryFailure()
	}
}

func (g *journalMetricsGate) Reachable(value bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		if metrics, ok := g.metrics.(auditjournal.ReachabilityMetrics); ok {
			metrics.Reachable(value)
		}
	}
}

func (g *journalMetricsGate) QueueDepth(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.QueueDepth(n)
	}
}

func (g *journalMetricsGate) QueueCapacity(n int64) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.active {
		g.metrics.QueueCapacity(n)
	}
}
