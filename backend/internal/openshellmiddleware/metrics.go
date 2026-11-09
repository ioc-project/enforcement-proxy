// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshellmiddleware

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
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

type responseDiagnostic uint8

const (
	responseExpired responseDiagnostic = iota
	responseAmbiguous
	responseCorrelationFull
	responseUnlinked
	responseTargetMismatch
	responseCapacityFull
	controlTrackingFull
	responseControlSkip
	responseDiagnosticCount
)

var responseReasons = [...]string{"correlation_expired", "correlation_ambiguous", "correlation_capacity",
	"correlation_missing", "target_mismatch", "capture_capacity", "control_tracking_capacity", "protocol_control"}

// Fixed reason cardinality and one log per reason per 30 seconds. Totals count
// diagnostic events, not distinct lost records (one request can cause several).
type responseDiagnostics struct {
	mu      sync.Mutex
	totals  [responseDiagnosticCount]uint64
	lastLog [responseDiagnosticCount]time.Time
}

func (m *responseDiagnostics) add(reason responseDiagnostic) { m.addAt(reason, time.Now()) }

func (m *responseDiagnostics) addAt(reason responseDiagnostic, now time.Time) {
	m.mu.Lock()
	m.totals[reason]++
	total := m.totals[reason]
	log := m.lastLog[reason].IsZero() || now.Sub(m.lastLog[reason]) >= 30*time.Second
	if log {
		m.lastLog[reason] = now
	}
	m.mu.Unlock()
	if !log {
		return
	}
	level, stage := slog.LevelWarn, "response.observation_unavailable"
	if reason == responseControlSkip {
		level, stage = slog.LevelDebug, "response.control_skipped"
	}
	if reason == controlTrackingFull {
		stage = "response.control_tracking_full"
	}
	slog.Log(context.Background(), level, "OpenShell response diagnostic", "stage", stage, "reason", responseReasons[reason], "total", total)
}
