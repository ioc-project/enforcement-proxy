// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package correlation

import (
	"sync"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/diagnostics"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

type Tracker struct {
	mu                  sync.Mutex
	entries             map[string]Entry
	responseDiagnostics *diagnostics.Counter
}

// New creates an independent bounded registry; nil selects independent diagnostics.
func New(counter *diagnostics.Counter) *Tracker {
	if counter == nil {
		counter = new(diagnostics.Counter)
	}
	return &Tracker{entries: map[string]Entry{}, responseDiagnostics: counter}
}
func (h *Tracker) Len() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.entries) }

type Entry struct {
	Record           req.Record
	Context          req.MiddlewareContext
	Started, Expires time.Time
	Ambiguous        bool
	Control          bool
}

func pendingKey(sandbox, request string) string { return sandbox + "|" + request }

func (h *Tracker) Retain(p Entry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	for key, entry := range h.entries {
		if !now.Before(entry.Expires) {
			delete(h.entries, key)
			if !entry.Control {
				h.responseDiagnostics.Add(diagnostics.Expired)
			}
		}
	}
	key := pendingKey(p.Context.SandboxID, p.Context.RequestID)
	if previous, exists := h.entries[key]; exists {
		// Keep the ambiguity marker for the whole correlation window. Removing
		// it would let a third use of the ID match an older response.
		expires := p.Expires
		if previous.Expires.After(expires) {
			expires = previous.Expires
		}
		h.entries[key] = Entry{Ambiguous: true, Control: previous.Control && p.Control, Expires: expires}
		if !previous.Control || !p.Control {
			h.responseDiagnostics.Add(diagnostics.Ambiguous)
		}
		return
	}
	if len(h.entries) >= 1024 {
		if p.Control {
			h.responseDiagnostics.Add(diagnostics.ControlTrackingFull)
		} else {
			h.responseDiagnostics.Add(diagnostics.CorrelationFull)
		}
		return
	}
	h.entries[key] = p
}

func (h *Tracker) Take(sandbox, request string) (Entry, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := pendingKey(sandbox, request)
	p, ok := h.entries[key]
	if !ok {
		h.responseDiagnostics.Add(diagnostics.Unlinked)
		return Entry{}, false
	}
	if p.Ambiguous && time.Now().Before(p.Expires) {
		if p.Control {
			h.responseDiagnostics.Add(diagnostics.ControlSkip)
		} else {
			h.responseDiagnostics.Add(diagnostics.Ambiguous)
		}
		return Entry{}, false
	}
	delete(h.entries, key)
	if !time.Now().Before(p.Expires) {
		if p.Control {
			h.responseDiagnostics.Add(diagnostics.ControlSkip)
		} else {
			h.responseDiagnostics.Add(diagnostics.Expired)
		}
		return Entry{}, false
	}
	return p, true
}
