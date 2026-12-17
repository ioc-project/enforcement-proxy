// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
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

func TestNodeGuardStartupRequiresCurrentRolloutOnEveryNode(t *testing.T) {
	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "guard", Namespace: "system", Generation: 2},
		Status: appsv1.DaemonSetStatus{ObservedGeneration: 2, DesiredNumberScheduled: 2, CurrentNumberScheduled: 2, UpdatedNumberScheduled: 2, NumberReady: 2, NumberAvailable: 2}}
	ds.Spec.Template.Annotations = map[string]string{"ioc.cisco.com/node-guard-revision": "wanted"}
	for name, change := range map[string]func(*appsv1.DaemonSet){
		"previous release": func(d *appsv1.DaemonSet) { d.Spec.Template.Annotations = nil },
		"old status":       func(d *appsv1.DaemonSet) { d.Status.ObservedGeneration-- },
		"empty":            func(d *appsv1.DaemonSet) { d.Status = appsv1.DaemonSetStatus{ObservedGeneration: 2} },
		"rolling":          func(d *appsv1.DaemonSet) { d.Status.UpdatedNumberScheduled-- },
		"waiting for CNI":  func(d *appsv1.DaemonSet) { d.Status.NumberReady-- },
		"not available":    func(d *appsv1.DaemonSet) { d.Status.NumberAvailable-- },
		"deleting":         func(d *appsv1.DaemonSet) { now := metav1.Now(); d.DeletionTimestamp = &now },
	} {
		t.Run(name, func(t *testing.T) {
			copy := ds.DeepCopy()
			change(copy)
			if guardInstalled(copy, "wanted") {
				t.Fatal("admitted unqualified installer")
			}
		})
	}
	client := fake.NewSimpleClientset(ds)
	sets := client.AppsV1().DaemonSets("system")
	if err := waitForNodeGuard(context.Background(), sets, "", ""); err != nil || len(client.Actions()) != 0 {
		t.Fatal("disabled guard accessed Kubernetes")
	}
	if err := waitForNodeGuard(context.Background(), sets, "guard", "wanted"); err != nil {
		t.Fatal(err)
	}
	if err := waitForNodeGuard(context.Background(), sets, "guard", ""); err == nil {
		t.Fatal("accepted incomplete settings")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitForNodeGuard(ctx, sets, "missing", "wanted"); err == nil {
		t.Fatal("cancelled wait succeeded")
	}
}
