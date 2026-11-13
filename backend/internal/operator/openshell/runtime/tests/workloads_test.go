// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"context"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	openruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/runtime"
	topology "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestOpenShellQuiescingPreservesConcurrentOwnerScale(t *testing.T) {
	c, cfg, source, ids := optest.TopologyFixture(t)
	r := &openruntime.Runtime{Client: c, Config: cfg}
	plan, err := (&topology.Builder{Reader: r, Config: r.Config}).Build(context.Background(), source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	dep := plan.Workloads["agent"].Deployment.DeepCopy()
	two := int32(2)
	dep.Spec.Replicas = &two
	if err := r.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	b := kube.Object(kube.BindingGVK, "team", "binding")
	if err := r.StopOriginals(context.Background(), b, plan); err == nil {
		t.Fatal("stale desired scaling was overwritten")
	}
	current := dep.DeepCopy()
	if err := r.Get(context.Background(), client.ObjectKeyFromObject(dep), current); err != nil {
		t.Fatal(err)
	}
	if current.Spec.Replicas == nil || *current.Spec.Replicas != 2 {
		t.Fatal("owner scaling lost during OpenShell adoption")
	}
}

func TestOpenShellClaimsAlreadyStoppedSourceWithoutStartingIt(t *testing.T) {
	c, cfg, source, ids := optest.TopologyFixture(t)
	ctx := context.Background()
	r := &openruntime.Runtime{Client: c, Config: cfg}
	initial, err := (&topology.Builder{Reader: r, Config: cfg}).Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	dep := initial.Workloads["agent"].Deployment.DeepCopy()
	zero := int32(0)
	dep.Spec.Replicas = &zero
	if dep.Annotations == nil {
		dep.Annotations = map[string]string{}
	}
	dep.Annotations[topology.ReplicasAnnotation] = "1"
	if err := r.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	staged, err := (&topology.Builder{Reader: r, Config: cfg}).Build(ctx, source, ids, nil, "binding")
	if err != nil {
		t.Fatal(err)
	}
	b := kube.Object(kube.BindingGVK, "team", "binding")
	if err := r.StopOriginals(ctx, b, staged); err != nil {
		t.Fatal(err)
	}
	current := dep.DeepCopy()
	if err := r.Get(ctx, client.ObjectKeyFromObject(dep), current); err != nil {
		t.Fatal(err)
	}
	if current.Spec.Replicas == nil || *current.Spec.Replicas != 0 || current.Annotations[topology.BindingAnnotation] != "binding" || current.Annotations[topology.ReplicasAnnotation] != "1" {
		t.Fatal("stopped source was not claimed with its native intent preserved")
	}
}
