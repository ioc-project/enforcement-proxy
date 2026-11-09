// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"testing"
	"time"
)

func TestDockerEventsAreScopedAndCannotAssertAnIdentity(t *testing.T) {
	for _, test := range []struct {
		raw    string
		wanted bool
	}{
		{`{"project":"selected","type":"container","action":"die"}`, true},
		{`{"project":"selected","type":"network","action":"disconnect"}`, true},
		{`{"project":"other","type":"container","action":"die"}`, false},
		{`{"project":"selected","type":"container","action":"exec_start"}`, false},
		{`{"project":"selected","type":"container","action":""}`, false},
		{`{"project":"selected","type":"container","action":"die","agent_id":"claim"}`, false},
		{`{"project":"selected","project":"other","type":"container","action":"die"}`, false},
	} {
		if got := scopedDockerEvent([]byte(test.raw), "selected"); got != test.wanted {
			t.Fatalf("event selection: got %v wanted %v", got, test.wanted)
		}
	}
}
func TestDockerEventsCoalesceWithoutDelayingCancellation(t *testing.T) {
	changed := make(chan struct{}, 1)
	notifyDockerChange(changed)
	notifyDockerChange(changed)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	if waitDockerReconcile(ctx, changed) {
		t.Fatal("cancelled controller continued")
	}
	if time.Since(started) > time.Second {
		t.Fatal("event burst delayed cancellation")
	}
}
