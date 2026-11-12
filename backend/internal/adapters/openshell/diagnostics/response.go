// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package diagnostics

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

type Reason uint8

const (
	Expired Reason = iota
	Ambiguous
	CorrelationFull
	Unlinked
	TargetMismatch
	CapacityFull
	ControlTrackingFull
	ControlSkip
	ReasonCount
)

var responseReasons = [...]string{"correlation_expired", "correlation_ambiguous", "correlation_capacity",
	"correlation_missing", "target_mismatch", "capture_capacity", "control_tracking_capacity", "protocol_control"}

// Fixed reason cardinality and one log per reason per 30 seconds. Totals count
// diagnostic events, not distinct lost records (one request can cause several).
type Counter struct {
	mu      sync.Mutex
	totals  [ReasonCount]uint64
	lastLog [ReasonCount]time.Time
}

func (m *Counter) Add(reason Reason) { m.AddAt(reason, time.Now()) }

func (m *Counter) AddAt(reason Reason, now time.Time) {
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
	if reason == ControlSkip {
		level, stage = slog.LevelDebug, "response.control_skipped"
	}
	if reason == ControlTrackingFull {
		stage = "response.control_tracking_full"
	}
	slog.Log(context.Background(), level, "OpenShell response diagnostic", "stage", stage, "reason", responseReasons[reason], "total", total)
}

func (m *Counter) Count(reason Reason) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.totals[reason]
}
func (r Reason) String() string { return responseReasons[r] }
