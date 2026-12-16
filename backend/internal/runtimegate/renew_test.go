// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate

import (
	"testing"
	"time"
)

func TestLocalRenewalStopsAtCredentialOrLeaseExpiry(t *testing.T) {
	now := time.Now().UTC()
	limit := now.Add(time.Minute)
	s := State{Epoch: "e", Generation: "g"}
	if s.RenewUntil(now, limit) != nil || s.RenewUntil(now.Add(5*time.Second), limit) != nil || s.Revision != 2 || s.ExpiresAt.Sub(now) > DefaultMaxLease {
		t.Fatal("unexpected lease", s)
	}
	before := s
	if s.RenewUntil(now.Add(6*time.Second), now.Add(26*time.Second)) == nil || s.RenewUntil(s.ExpiresAt, limit) == nil || s != before {
		t.Fatal("expired credentials or lease renewed")
	}
	s.Revoked = true
	if s.RenewUntil(now.Add(7*time.Second), limit) == nil {
		t.Fatal("revoked lease renewed")
	}
}
