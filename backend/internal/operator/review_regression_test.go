// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestProductionRetirementReleasesOnlyOwnFinalizerAfterWorkloadGone(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := canonicalStageFixture(t)
	binding := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	binding.SetFinalizers(append(binding.GetFinalizers(), "foreign.example/keep"))
	if err := c.Update(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, source); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if !contains(binding.GetFinalizers(), finalizer) {
		t.Fatal("guard released while workload runs")
	}
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if contains(binding.GetFinalizers(), finalizer) || !contains(binding.GetFinalizers(), "foreign.example/keep") {
		t.Fatal(binding.GetFinalizers())
	}
}
func TestProductionConflictValidationIsScopedToWorkloadNamespace(t *testing.T) {
	for _, namespace := range []string{"other", "team"} {
		t.Run(namespace, func(t *testing.T) {
			r, c, _, source := canonicalStageFixture(t)
			other := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: r.Config.Namespace, Name: "malformed", Labels: map[string]string{IdentityConfigLabel: "true"}}, Data: map[string]string{"namespace": namespace, "identity.yaml": "[invalid"}}
			if err := c.Create(context.Background(), other); err != nil {
				t.Fatal(err)
			}
			canonicalReconcile(t, r, source.Name)
			got := &corev1.ConfigMap{}
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(source), got); err != nil {
				t.Fatal(err)
			}
			if namespace == "other" && got.Annotations["ioc.cisco.com/phase"] == "Suspended" {
				t.Fatal(got.Annotations)
			}
			if namespace == "team" && got.Annotations["ioc.cisco.com/phase"] != "Suspended" {
				t.Fatal(got.Annotations)
			}
		})
	}
}

func TestProductionRetirementWaitsForLastPodAndCleansDeletedBinding(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := canonicalStageFixture(t)
	binding := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "old-pod", Namespace: "team", Labels: map[string]string{ownerLabel: binding.GetName()}}}
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, source); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal("released binding with live Pod", err)
	}
	requests := r.requestsForObject(ctx, pod)
	if len(requests) != 1 || requests[0].Name != identityRequestPrefix+source.Name {
		t.Fatal("retirement event lost", requests)
	}
	if err := c.Delete(ctx, pod); err != nil {
		t.Fatal(err)
	}
	for _, request := range requests {
		if _, err := r.Reconcile(ctx, request); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); !apierrors.IsNotFound(err) {
		t.Fatal("binding remained terminating", err)
	}
}

func TestProductionRetirementRetainsUnlabelledOwnedPod(t *testing.T) {
	ctx := context.Background()
	r, c, dep, pod, source := canonicalPodFixture(t)
	binding := Object(BindingGVK, dep.Namespace, BindingName(source.Name, dep.Name))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	pod.Labels = nil
	if err := c.Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, source); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal("released guard for owned Pod with changed labels", err)
	}
	if !contains(binding.GetFinalizers(), finalizer) {
		t.Fatal("released guard for owned Pod with changed labels")
	}
}
