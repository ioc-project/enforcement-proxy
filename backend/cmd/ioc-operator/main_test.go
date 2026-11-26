// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
)

func TestLeaderElectionID(t *testing.T) {
	seen := map[string]bool{}
	for _, installation := range []string{"team-a", "team-b", "team/A", "team/a", strings.Repeat("long installation!", 100)} {
		id := leaderElectionID(installation)
		if id != leaderElectionID(installation) || seen[id] || id == "ioc-operator.ioc.cisco.com" {
			t.Fatalf("unstable, colliding or legacy lease name for %q: %s", installation, id)
		}
		if errors := validation.IsDNS1123Subdomain(id); len(errors) != 0 {
			t.Fatalf("invalid lease name %q: %v", id, errors)
		}
		seen[id] = true
	}
}

func TestInstallationLeadersAndReplicaShareExpectedLeases(t *testing.T) {
	// Exercise client-go election against one fake API; no live cluster is needed.
	client := fake.NewClientset()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	var running sync.WaitGroup
	defer func() { cancel(); running.Wait() }()
	start := func(installation, replica string) (<-chan struct{}, <-chan string) {
		t.Helper()
		started, observed := make(chan struct{}, 1), make(chan string, 4)
		elector, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{
			Lock: &resourcelock.LeaseLock{
				LeaseMeta: metav1.ObjectMeta{Namespace: "operators", Name: leaderElectionID(installation)},
				Client:    client.CoordinationV1(), LockConfig: resourcelock.ResourceLockConfig{Identity: replica},
			},
			LeaseDuration: 5 * time.Second, RenewDeadline: 3 * time.Second, RetryPeriod: 50 * time.Millisecond,
			Callbacks: leaderelection.LeaderCallbacks{
				OnStartedLeading: func(context.Context) { started <- struct{}{} },
				OnStoppedLeading: func() {},
				OnNewLeader:      func(identity string) { observed <- identity },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		running.Go(func() { elector.Run(ctx) })
		return started, observed
	}
	for _, installation := range []string{"a", "b"} {
		started, _ := start(installation, installation+"-first")
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatalf("installation %s could not acquire its own lease", installation)
		}
	}
	started, observed := start("a", "a-second")
	select {
	case identity := <-observed:
		if identity != "a-first" {
			t.Fatalf("replica observed %q instead of the existing installation leader", identity)
		}
	case <-ctx.Done():
		t.Fatal("replica did not observe the existing leader")
	}
	select {
	case <-started:
		t.Fatal("two replicas of one installation became leader")
	default:
	}
	leases, err := client.CoordinationV1().Leases("operators").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(leases.Items) != 2 {
		t.Fatalf("expected two installation leases, got %d", len(leases.Items))
	}
}
