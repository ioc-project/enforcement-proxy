// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package admission supplies bounded nonblocking permits shared by adapter embeddings.
package admission

type Semaphore struct{ slots chan struct{} }

func New(capacity int) *Semaphore { return &Semaphore{slots: make(chan struct{}, capacity)} }
func (s *Semaphore) TryAcquire() bool {
	select {
	case s.slots <- struct{}{}:
		return true
	default:
		return false
	}
}
func (s *Semaphore) Release()      { <-s.slots }
func (s *Semaphore) Capacity() int { return cap(s.slots) }
func (s *Semaphore) InUse() int    { return len(s.slots) }
