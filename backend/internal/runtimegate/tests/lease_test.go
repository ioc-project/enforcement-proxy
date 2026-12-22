// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate_test

import (
	"path/filepath"
	"testing"
	"time"

	runtimegate "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func TestLeaseFollowsTheCFBudget(t *testing.T) {
	for budget, want := range map[time.Duration]time.Duration{2 * time.Second: 30 * time.Second, 10 * time.Second: 30 * time.Second, 310 * time.Second: 330 * time.Second} {
		if got := runtimegate.LeaseFor(budget); got != want {
			t.Fatalf("CF budget %s: got lease %s, want %s", budget, got, want)
		}
	}
}

func TestAdmissionLeaseFollowsTheConfiguredLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activation.json")
	gate, err := runtimegate.NewFile(path, "installation-1", "generation-1")
	if err != nil {
		t.Fatal(err)
	}
	writeState(t, path, runtimegate.State{Epoch: "installation-1", Generation: "generation-1", Revision: 1, ExpiresAt: time.Now().Add(400 * time.Second)})
	t.Cleanup(func() { runtimegate.SetMaxLease(0) })

	admission, err := runtimegate.Begin(gate)
	if err != nil || time.Until(admission.Deadline()) > runtimegate.DefaultMaxLease {
		t.Fatalf("default lease must cap the admission at %s: %v", runtimegate.DefaultMaxLease, err)
	}

	runtimegate.SetMaxLease(330 * time.Second)
	admission, err = runtimegate.Begin(gate)
	remaining := time.Until(admission.Deadline())
	if err != nil || remaining <= runtimegate.DefaultMaxLease || remaining > 330*time.Second {
		t.Fatalf("a 330s lease must cap the admission between 30s and 330s, got %s: %v", remaining, err)
	}
}
