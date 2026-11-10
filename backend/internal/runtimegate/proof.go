// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate

import "time"

// Admission retains the exact bounded lease under which authorization began.
// A subsequent renewal cannot extend an outstanding decision's validity.
type Admission struct {
	Proof      State
	checkpoint uint64
	deadline   time.Time
	now        func() time.Time
}

func Begin(checker Checker) (Admission, error) {
	return BeginWithClock(checker, time.Now)
}

// BeginWithClock retains the host clock together with the original admission lease.
func BeginWithClock(checker Checker, clock func() time.Time) (Admission, error) {
	if clock == nil {
		clock = time.Now
	}
	token, err := Checkpoint(checker)
	if err != nil {
		return Admission{}, err
	}
	proof, err := Proof(checker)
	if err != nil {
		return Admission{}, err
	}
	now := clock()
	if proof.Revoked || proof.Revision == 0 || proof.Epoch == "" || proof.Generation == "" || !now.Before(proof.ExpiresAt) {
		return Admission{}, ErrInactive
	}
	remaining := min(proof.ExpiresAt.Sub(now), DefaultMaxLease)
	if err := CheckCheckpoint(checker, token); err != nil {
		return Admission{}, err
	}
	return Admission{Proof: proof, checkpoint: token, deadline: now.Add(remaining), now: clock}, nil
}

// Deadline returns the bounded lifetime of the held authorization.
func (admission Admission) Deadline() time.Time { return admission.deadline }

func (admission Admission) Check(checker Checker) error {
	clock := admission.now
	if clock == nil {
		clock = time.Now
	}
	now := clock()
	if !now.Before(admission.Proof.ExpiresAt) || !now.Before(admission.deadline) {
		return ErrInactive
	}
	return CheckCheckpoint(checker, admission.checkpoint)
}

// Checkpoint captures the invalidation boundary before authorization starts.
// Valid renewals preserve it; any observed retirement invalidates earlier
// decisions even when the same generation later becomes active again.
func Checkpoint(checker Checker) (uint64, error) {
	gate, ok := checker.(interface{ Checkpoint() (uint64, error) })
	if !ok {
		return 0, ErrInactive
	}
	return gate.Checkpoint()
}

func CheckCheckpoint(checker Checker, token uint64) error {
	gate, ok := checker.(interface{ CheckCheckpoint(uint64) error })
	if !ok || token == 0 {
		return ErrInactive
	}
	return gate.CheckCheckpoint(token)
}

func (g *FileGate) Checkpoint() (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkLocked(); err != nil {
		return 0, err
	}
	return g.invalidations, nil
}

func (g *FileGate) CheckCheckpoint(token uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkLocked(); err != nil {
		return err
	}
	if token == 0 || token != g.invalidations {
		return ErrInactive
	}
	return nil
}

func (g *KubernetesGate) Checkpoint() (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkLocked(); err != nil {
		return 0, err
	}
	return g.invalidations, nil
}

func (g *KubernetesGate) CheckCheckpoint(token uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkLocked(); err != nil {
		return err
	}
	if token == 0 || token != g.invalidations {
		return ErrInactive
	}
	return nil
}

// Proof returns the bounded activation which authorized this runtime. Hosts
// compare it with their own independently read gate immediately before effect.
func Proof(checker Checker) (State, error) {
	grant, ok := checker.(interface{ Grant() (State, error) })
	if !ok {
		return State{}, ErrInactive
	}
	return grant.Grant()
}
func (g *FileGate) Grant() (State, error) {
	if err := g.Check(); err != nil {
		return State{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inactive {
		return State{}, ErrInactive
	}
	return g.observed, nil
}
func (g *KubernetesGate) Grant() (State, error) {
	if err := g.Check(); err != nil {
		return State{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return State{}, ErrInactive
	}
	return g.observed.State, nil
}
