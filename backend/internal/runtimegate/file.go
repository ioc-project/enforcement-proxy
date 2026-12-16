// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package runtimegate fences runtime admissions with controller-owned local
// activation state. It performs no discovery or network calls.
package runtimegate

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const DefaultMaxLease = 30 * time.Second
const maxStateBytes = 4096

// ErrInactive deliberately excludes the path, identity and control-file bytes.
var ErrInactive = errors.New("runtime activation is unavailable or invalid")

// State is atomically replaced by the controller. Every renewal or other
// modification must advance Revision, including revocation and replacement.
type State struct {
	Epoch      string    `json:"epoch"`
	Generation string    `json:"generation"`
	Revision   uint64    `json:"revision"`
	Revoked    bool      `json:"revoked"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// RenewUntil advances a local generation without extending it beyond its
// credentials. A revoked generation cannot be revived by renewal.
func (s *State) RenewUntil(now, limit time.Time) error {
	expires := now.UTC().Add(20 * time.Second)
	if s.Revoked || s.Epoch == "" || s.Generation == "" || !expires.Before(limit) ||
		(s.Revision > 0 && !now.Before(s.ExpiresAt)) {
		return ErrInactive
	}
	s.Revision++
	s.ExpiresAt = expires
	return nil
}

// Clock provides a coherent wall and monotonic observation for activation leases.
type Clock interface {
	Sample() (time.Time, time.Duration)
}

type systemClock struct{ origin time.Time }

func (c systemClock) Sample() (time.Time, time.Duration) {
	now := time.Now()
	return now, now.Sub(c.origin)
}

// FileGate is shared by requests using one immutable runtime configuration.
// Checks serialize observations and read the current regular file each time;
// no background worker or shutdown hook is needed.
type FileGate struct {
	mu            sync.Mutex
	path          string
	epoch         string
	generation    string
	clock         Clock
	observed      State
	deadline      time.Duration
	inactive      bool
	invalidations uint64
}

// NewFile configures a gate without requiring activation at process startup.
// Missing or invalid state blocks Check until a valid revision is published.
func NewFile(path, epoch, generation string) (*FileGate, error) {
	return NewFileWithClock(path, epoch, generation, nil)
}

// NewFileWithClock uses an explicit host clock; nil selects the system clock.
func NewFileWithClock(path, epoch, generation string, source Clock) (*FileGate, error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) || strings.TrimSpace(epoch) == "" || strings.TrimSpace(generation) == "" {
		return nil, errors.New("runtime activation requires an absolute file path, epoch and generation")
	}
	if source == nil {
		source = systemClock{origin: time.Now()}
	}
	return &FileGate{path: path, epoch: epoch, generation: generation, clock: source, invalidations: 1}, nil
}

func (g *FileGate) Check() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.checkLocked()
}
func (g *FileGate) invalidateLocked() {
	g.inactive = true
	if g.invalidations != 0 {
		g.invalidations++
	}
}
func (g *FileGate) checkLocked() error {
	if g.invalidations == 0 {
		logInvalidObservation("invalidation_overflow", 0, g.observed.Revision)
		return ErrInactive
	}
	s, err := readState(g.path)
	if err != nil {
		g.invalidateLocked()
		return ErrInactive
	}
	now, elapsed := g.clock.Sample()
	if s.Revision < g.observed.Revision {
		logInvalidObservation("revision_rollback", s.Revision, g.observed.Revision)
		g.invalidateLocked()
		return ErrInactive
	}
	reason := "inactive_revision"
	if s.Revision > g.observed.Revision {
		g.observed = s
		g.inactive = s.Revoked || s.Epoch != g.epoch || s.Generation != g.generation
		if s.Revoked {
			reason = "revoked"
		} else if g.inactive {
			reason = "generation_mismatch"
		}
		remaining := s.ExpiresAt.Sub(now)
		if remaining > DefaultMaxLease {
			remaining = DefaultMaxLease
		}
		g.deadline = elapsed + remaining
	} else if !sameState(s, g.observed) {
		// Mutating a revision cannot renew or restore its validity.
		g.inactive = true
		reason = "revision_mutation"
	}
	if !now.Before(s.ExpiresAt) || elapsed >= g.deadline {
		g.inactive = true
		reason = "expired"
	}
	if g.inactive {
		logInvalidObservation(reason, s.Revision, g.observed.Revision)
		g.invalidateLocked()
		return ErrInactive
	}
	return nil
}

// Observation diagnostics use fixed categories and revision counters only.
// Paths, control bytes and canonical identities never enter these events.
func logInvalidObservation(cause string, revision, observed uint64) {
	slog.Warn("Runtime activation observation rejected", "stage", "runtime_activation.invalid", "cause", cause, "state_revision", revision, "observed_revision", observed)
}

func invalidFileState(cause string) (State, error) {
	logInvalidObservation(cause, 0, 0)
	return State{}, ErrInactive
}

func sameState(a, b State) bool {
	return a.Epoch == b.Epoch && a.Generation == b.Generation && a.Revision == b.Revision && a.Revoked == b.Revoked && a.ExpiresAt.Equal(b.ExpiresAt)
}

func readState(path string) (State, error) {
	// Nonblocking open prevents an accidentally mounted FIFO from holding an
	// Envoy worker indefinitely. Check the opened descriptor to avoid a stat/open
	// race; read-only symlinks remain compatible with projected mount layouts.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return invalidFileState("open")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxStateBytes {
		return invalidFileState("stat")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil || len(raw) > maxStateBytes {
		return invalidFileState("read")
	}
	state, err := decodeState(raw)
	if err != nil {
		return invalidFileState("decode")
	}
	return state, nil
}

func decodeState(raw []byte) (State, error) {
	var s State
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return State{}, ErrInactive
	}
	fields := map[string]any{"epoch": &s.Epoch, "generation": &s.Generation, "revision": &s.Revision, "revoked": &s.Revoked, "expires_at": &s.ExpiresAt}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] == nil {
			return State{}, ErrInactive
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, fields[key]) != nil {
			return State{}, ErrInactive
		}
		delete(fields, key)
	}
	if _, err := d.Token(); err != nil || len(fields) != 0 || s.Revision == 0 || s.Epoch == "" || s.Generation == "" || s.ExpiresAt.IsZero() {
		return State{}, ErrInactive
	}
	if _, err := d.Token(); err != io.EOF {
		return State{}, ErrInactive
	}
	return s, nil
}
