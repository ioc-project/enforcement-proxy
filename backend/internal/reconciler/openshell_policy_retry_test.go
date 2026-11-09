// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func openShellPolicyRetryFixture(t *testing.T, run func(context.Context) error) (*DockerRuntime, openShellReceipt) {
	t.Helper()
	r := openShellReceipt{ClientID: strings.Repeat("b", 64), Gateway: OpenShellOptions{Gateway: "test", Endpoint: "https://gateway.example:18820"}}
	d := &DockerRuntime{}
	d.run = func(ctx context.Context, command dockerRuntimeCommand) ([]byte, error) {
		t.Helper()
		want := []string{"exec", r.ClientID, "openshell", "--gateway", "test", "--gateway-endpoint", r.Gateway.Endpoint, "--workspace", "default", "--color", "never", "policy", "set", "owned-sandbox", "--policy", "/state/immutable-policy.json"}
		if !slices.Equal(command.Args, want) {
			t.Fatalf("retry changed the scoped policy command: %v", command.Args)
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 10*time.Second {
			t.Fatal("CLI attempt has no bounded ten-second deadline")
		}
		return nil, run(ctx)
	}
	return d, r
}

func TestOpenShellPolicyInstallRetriesTransientFailure(t *testing.T) {
	calls := 0
	var first time.Time
	d, r := openShellPolicyRetryFixture(t, func(ctx context.Context) error {
		calls++
		if calls == 1 {
			first = time.Now()
			return errors.New("middleware channel unavailable")
		}
		if time.Since(first) < 500*time.Millisecond {
			t.Fatal("policy retry did not pause")
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := d.installOpenShellPolicy(ctx, r, "owned-sandbox", "/state/immutable-policy.json"); err != nil || calls != 2 {
		t.Fatalf("transient policy install did not recover: calls=%d err=%v", calls, err)
	}
}

func TestOpenShellPolicyInstallHonorsCancellation(t *testing.T) {
	for _, alreadyCanceled := range []bool{false, true} {
		t.Run(map[bool]string{false: "during-attempt", true: "before-attempt"}[alreadyCanceled], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			d, r := openShellPolicyRetryFixture(t, func(context.Context) error {
				calls++
				cancel()
				return errors.New("middleware channel unavailable")
			})
			if alreadyCanceled {
				cancel()
			}
			if err := d.installOpenShellPolicy(ctx, r, "owned-sandbox", "/state/immutable-policy.json"); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation was not propagated: %v", err)
			}
			wantCalls := 1
			if alreadyCanceled {
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Fatalf("policy retried after cancellation: calls=%d", calls)
			}
		})
	}
}

func TestOpenShellPolicyInstallPersistentFailureExpires(t *testing.T) {
	calls := 0
	d, r := openShellPolicyRetryFixture(t, func(context.Context) error {
		calls++
		return errors.New("middleware remains unavailable")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()
	if err := d.installOpenShellPolicy(ctx, r, "owned-sandbox", "/state/immutable-policy.json"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("persistent policy failure did not expire: %v", err)
	}
	if calls < 1 || calls > 2 {
		t.Fatalf("unexpected retry count before the bounded deadline: %d", calls)
	}
}
