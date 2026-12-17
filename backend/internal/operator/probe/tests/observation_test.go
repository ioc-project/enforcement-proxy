// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package probe_test

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	nativeprobe "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/probe"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type countingObservationProbe struct {
	projections int
	calls       int
	ready       bool
	err         error
}

func (p *countingObservationProbe) Check(context.Context, corev1.Pod, common.Release) (bool, bool, error) {
	p.calls++
	return p.ready, true, p.err
}

func (p *countingObservationProbe) CheckProjection(context.Context, corev1.Pod, string) error {
	p.projections++
	return p.err
}

func observationProfileClient(t *testing.T) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "binding-profile", Namespace: "team", UID: "profile", ResourceVersion: "1"}}).Build()
}

func TestProjectionIsReadAgainEvenForAnUnchangedPod(t *testing.T) {
	base := &countingObservationProbe{ready: true}
	probe := nativeprobe.Observe(base, time.Now(), observationProfileClient(t))
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team", UID: "pod", ResourceVersion: "1"}}
	if err := probe.CheckProjection(context.Background(), pod, "expected"); err != nil {
		t.Fatal(err)
	}
	base.err = errors.New("volume unavailable")
	if err := probe.CheckProjection(context.Background(), pod, "expected"); !errors.Is(err, base.err) || base.projections != 2 {
		t.Fatal("a prior observation hid an unreadable volume")
	}
}

func TestReconcileProbeSharesOnlyCurrentSuccessfulPodObservations(t *testing.T) {
	base := &countingObservationProbe{ready: true}
	reader := observationProfileClient(t)
	probe := nativeprobe.Observe(base, time.Now(), reader)
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Labels: map[string]string{kube.OwnerLabel: "binding"}, UID: "pod", ResourceVersion: "1"}}
	for range 6 {
		if ready, auditCFN, err := probe.Check(context.Background(), pod, common.Release{ID: "release"}); err != nil || !ready || !auditCFN {
			t.Fatal(ready, auditCFN, err)
		}
	}
	if base.calls != 1 {
		t.Fatalf("repeated graph checks issued %d native probes for one unchanged Pod", base.calls)
	}
	pod.ResourceVersion = "2"
	_, _, _ = probe.Check(context.Background(), pod, common.Release{ID: "release"})
	pod.UID = "replacement"
	_, _, _ = probe.Check(context.Background(), pod, common.Release{ID: "release"})
	_, _, _ = probe.Check(context.Background(), pod, common.Release{ID: "next-release"})
	_, _, _ = nativeprobe.Observe(base, time.Now(), reader).Check(context.Background(), pod, common.Release{ID: "next-release"})
	if base.calls != 5 {
		t.Fatalf("Pod/version/release/new-cycle changes reused observations: %d calls", base.calls)
	}
}

func TestReconcileProbeCannotRenewExpiredOrCanceledObservations(t *testing.T) {
	base := &countingObservationProbe{ready: true}
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Labels: map[string]string{kube.OwnerLabel: "binding"}, UID: "pod", ResourceVersion: "1"}}
	reader := observationProfileClient(t)
	probe := nativeprobe.Observe(base, time.Now().Add(-runtimegate.DefaultMaxLease), reader)
	if ready, _, err := probe.Check(context.Background(), pod, common.Release{}); err == nil || ready {
		t.Fatal("expired canonical observation admitted native probe")
	}
	if base.calls != 0 {
		t.Fatal("expired cycle performed another native probe")
	}
	probe = nativeprobe.Observe(base, time.Now(), reader)
	_, _, _ = probe.Check(context.Background(), pod, common.Release{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if ready, _, err := probe.Check(ctx, pod, common.Release{}); !errors.Is(err, context.Canceled) || ready {
		t.Fatal("canceled cycle reused cached success")
	}
	base.err = errors.New("unavailable")
	base.ready = false
	probe = nativeprobe.Observe(base, time.Now(), reader)
	_, _, _ = probe.Check(context.Background(), pod, common.Release{})
	base.err = nil
	base.ready = true
	if ready, _, err := probe.Check(context.Background(), pod, common.Release{}); err != nil || !ready {
		t.Fatal("failed native observation was retained")
	}
}

func TestReconcileProbeReobservesChangedProtectedProfile(t *testing.T) {
	reader := observationProfileClient(t)
	base := &countingObservationProbe{ready: true}
	probe := nativeprobe.Observe(base, time.Now(), reader)
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Labels: map[string]string{kube.OwnerLabel: "binding"}, UID: "pod", ResourceVersion: "1"}}
	_, _, _ = probe.Check(context.Background(), pod, common.Release{})
	profile := &corev1.ConfigMap{}
	if err := reader.Get(context.Background(), client.ObjectKey{Namespace: "team", Name: "binding-profile"}, profile); err != nil {
		t.Fatal(err)
	}
	profile.Data = map[string]string{"activation-kubernetes.json": "changed"}
	if err := reader.Update(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	_, _, _ = probe.Check(context.Background(), pod, common.Release{})
	if base.calls != 2 {
		t.Fatal("changed protected activation profile reused previous native observation")
	}
	if err := reader.Delete(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	if ready, _, err := probe.Check(context.Background(), pod, common.Release{}); err == nil || ready {
		t.Fatal("missing protected profile reused successful observation")
	}
}

func TestReconcileProbeExpiresCachedSuccess(t *testing.T) {
	reader := observationProfileClient(t)
	base := &countingObservationProbe{ready: true}
	now := time.Now()
	probe := (nativeprobe.Observer{Reader: reader, Now: func() time.Time { return now }}).Observe(base, now)
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Labels: map[string]string{kube.OwnerLabel: "binding"}, UID: "pod", ResourceVersion: "1"}}
	if ready, _, err := probe.Check(context.Background(), pod, common.Release{}); err != nil || !ready {
		t.Fatal(ready, err)
	}
	now = now.Add(runtimegate.DefaultMaxLease + time.Second)
	if ready, _, err := probe.Check(context.Background(), pod, common.Release{}); err == nil || ready {
		t.Fatal("cached success outlived canonical observation")
	}
	if base.calls != 1 {
		t.Fatal("expired cycle re-probed instead of failing closed")
	}
}
