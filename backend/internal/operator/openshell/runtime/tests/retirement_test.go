// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	openshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/state"
)

type emptyInventory struct{}

func (emptyInventory) OpenShellCommand(context.Context, corev1.Pod, []byte, []string) ([]byte, error) {
	return []byte(`{"sandboxes":[]}`), nil
}

type deletingInventory struct {
	sandbox native.Sandbox
	deleted bool
}

func (d *deletingInventory) OpenShellCommand(_ context.Context, _ corev1.Pod, input []byte, _ []string) ([]byte, error) {
	var command struct {
		Args []string `json:"args"`
	}
	if err := json.Unmarshal(input, &command); err != nil {
		return nil, err
	}
	if slices.Contains(command.Args, "delete") {
		if !slices.Equal(command.Args[len(command.Args)-3:], []string{"sandbox", "delete", d.sandbox.Name}) {
			return nil, fmt.Errorf("unsupported pinned CLI deletion flags: %v", command.Args)
		}
		d.deleted = true
		return []byte(`{}`), nil
	}
	return json.Marshal(map[string]any{"sandboxes": []native.Sandbox{d.sandbox}})
}

func TestRetirementWaitsForSandboxAndPhysicalPods(t *testing.T) {
	ctx := context.Background()
	r, c, _, _ := fixture(t)
	b := kube.Object(kube.BindingGVK, "team", "binding")
	b.SetUID("binding-uid")
	r.Revoke = func(context.Context, *unstructured.Unstructured, string) error { return nil }
	r.Native = &native.Client{Transport: emptyInventory{}}
	dep := openshell.Deployment(b, "client", "client-image", "generation")
	dep.UID = "client-deployment"
	dep.Status = appsv1.DeploymentStatus{UpdatedReplicas: 1, AvailableReplicas: 1}
	if err := c.Create(ctx, dep); err != nil {
		t.Fatal(err)
	}
	if err := c.Status().Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	controller := true
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "client-rs", Namespace: "team", UID: "client-rs", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: dep.Name, UID: dep.UID, Controller: &controller}}}}
	if err := c.Create(ctx, rs); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: *dep.Spec.Template.ObjectMeta.DeepCopy(), Spec: *dep.Spec.Template.Spec.DeepCopy()}
	pod.Namespace, pod.Name, pod.UID = "team", "client", "client-pod"
	pod.OwnerReferences = []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{ContainerID: "container", ImageID: "image", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if err := c.Status().Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	bound := native.Binding{Name: "sandbox", ID: "11111111-1111-1111-1111-111111111111"}
	receipt := state.Receipt{Sandboxes: map[string]native.Binding{"agent": bound}}
	values := map[string]string{"OPENSHELL_CLIENT_IMAGE": "client-image"}
	check := func(want bool) {
		t.Helper()
		got, err := r.RetireSandboxes(ctx, b, receipt, values)
		if err != nil || got != want {
			t.Fatalf("retired = %v, want %v: %v", got, want, err)
		}
	}
	check(false)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(dep.Spec.Template.Spec.Containers[0].Command, "--kubernetes-admin") {
		t.Fatal("retirement did not stop forwarding before deleting sandboxes")
	}
	if _, ready, err := r.AdministrativePod(ctx, b, values); ready || err != nil {
		t.Fatalf("old forwarding Pod accepted for retirement: ready=%v error=%v", ready, err)
	}
	// Simulate the new administration-only Pod after rollout, keeping all the
	// normal owner/image/readiness requirements in force.
	pod.Annotations = dep.Spec.Template.Annotations
	pod.Spec = *dep.Spec.Template.Spec.DeepCopy()
	if err := c.Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"v1beta1", "v1alpha1"} {
		gvk := schema.GroupVersionKind{Group: "agents.x-k8s.io", Version: version, Kind: "Sandbox"}
		c.Scheme().AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		cr := kube.Object(gvk, "team", "default--sandbox")
		if err := c.Create(ctx, cr); err != nil {
			t.Fatal(err)
		}
		check(false)
		if err := c.Delete(ctx, cr); err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	deleting := &deletingInventory{sandbox: native.Sandbox{ID: bound.ID, Name: bound.Name, Workspace: "default", Labels: map[string]string{native.OwnerLabel: receipt.Owner, native.GenerationLabel: native.GenerationLabelValue(receipt.Generation), native.WorkloadLabel: bound.Service}}}
	r.Native.Transport = deleting
	check(false)
	if !deleting.deleted {
		t.Fatal("owned sandbox was not deleted")
	}
	r.Native.Transport = emptyInventory{}
	for _, role := range []string{"workload", "supervisor", "owner-only"} {
		remaining := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: role, Namespace: "team", Labels: map[string]string{"openshell.ai/boundary-pair": bound.ID}}}
		if role == "owner-only" {
			remaining.Labels = nil
			remaining.OwnerReferences = []metav1.OwnerReference{{APIVersion: "agents.x-k8s.io/v1beta1", Kind: "Sandbox", Name: "default--sandbox", UID: "deleted-cr"}}
		}
		if err := c.Create(ctx, remaining); err != nil {
			t.Fatal(err)
		}
		check(false)
		if err := c.Delete(ctx, remaining); err != nil {
			t.Fatal(err)
		}
		check(true)
	}
	// An unavailable administrative client cannot prove native deletion.
	if err := c.Delete(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RetireSandboxes(ctx, b, receipt, values); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("expected unavailable client, got %v", err)
	}
}

func TestRetirementRollsOwnedAdministrativeClientBeforeUsingNewImage(t *testing.T) {
	ctx := context.Background()
	r, c, _, _ := fixture(t)
	b := kube.Object(kube.BindingGVK, "team", "binding")
	b.SetUID("binding-uid")
	revoked := false
	r.Revoke = func(context.Context, *unstructured.Unstructured, string) error { revoked = true; return nil }
	dep := openshell.Deployment(b, "client", "old-client-image", "generation")
	dep.UID = "client-deployment"
	if err := c.Create(ctx, dep); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"OPENSHELL_CLIENT_IMAGE": "new-client-image"}
	receipt := state.Receipt{Generation: "generation", Owner: state.Owner(b)}
	complete, err := r.RetireSandboxes(ctx, b, receipt, values)
	if err != nil || complete {
		t.Fatalf("administrative image update failed: complete=%v, err=%v", complete, err)
	}
	current := &appsv1.Deployment{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), current); err != nil {
		t.Fatal(err)
	}
	if !revoked {
		t.Fatal("client updated without revoking old grants")
	}
	if current.Spec.Template.Spec.Containers[0].Image != "new-client-image" || !slices.Contains(current.Spec.Template.Spec.Containers[0].Command, "--kubernetes-admin") {
		t.Fatal("owned client did not stage the desired administrative image")
	}
	// No physical Pod for the new template exists yet; no native command may run.
	if _, err := r.RetireSandboxes(ctx, b, receipt, values); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("unqualified new client was accepted: %v", err)
	}
}
