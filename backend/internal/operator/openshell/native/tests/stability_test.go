// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package native_test

import (
	"context"
	"slices"
	"testing"

	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type physicalView struct {
	client.Reader
	mutate func(client.ObjectList)
}

func (r physicalView) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if err := r.Reader.List(ctx, list, opts...); err != nil {
		return err
	}
	r.mutate(list)
	return nil
}

func TestPhysicalProofTracksProcessesAndFencesNotObservationMetadata(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = networkingv1.AddToScheme(scheme)
	gvk := schema.GroupVersionKind{Group: "agents.x-k8s.io", Version: "v1beta1", Kind: "Sandbox"}
	scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
	cr := &unstructured.Unstructured{}
	cr.SetGroupVersionKind(gvk)
	cr.SetName("default--native")
	cr.SetNamespace("team")
	cr.SetUID("cr")
	cr.SetLabels(map[string]string{"openshell.ai/sandbox-id": "sandbox", "openshell.ai/gateway-id": "gateway"})
	cr.SetAnnotations(map[string]string{"openshell.ai/sandbox-runtime-readiness": "ready", "openshell.ai/sandbox-workspace": "default", "openshell.ai/sandbox-runtime-generation": "run", "openshell.ai/sandbox-runtime-control-generation": "run", "openshell.ai/sandbox-runtime-control-connection": "runtime-initiated", "openshell.ai/sandbox-runtime-workload-uid": "workload", "openshell.ai/sandbox-runtime-supervisor-uid": "supervisor", "openshell.ai/sandbox-runtime-network-policy-uid": "fence", "openshell.ai/sandbox-runtime-network-policy-generation": "1", "openshell.ai/sandbox-runtime-control-policy-uid": "control", "openshell.ai/sandbox-runtime-control-policy-generation": "1"})
	enabled, disabled := true, false
	pod := func(role string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: role, Namespace: "team", UID: types.UID(role), Labels: map[string]string{"openshell.ai/boundary-role": role, "openshell.ai/boundary-pair": "sandbox"}, Annotations: map[string]string{"openshell.ai/sandbox-id": "sandbox"}, OwnerReferences: []metav1.OwnerReference{{APIVersion: gvk.GroupVersion().String(), Kind: "Sandbox", Name: cr.GetName(), UID: cr.GetUID()}}}, Spec: corev1.PodSpec{AutomountServiceAccountToken: &disabled, Containers: []corev1.Container{{Name: role, Image: role, SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, RunAsNonRoot: &enabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}, Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Name: role, ImageID: role, ContainerID: "containerd://" + role, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}}
	}
	fence := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "openshell-sandbox-workloads", Namespace: "team", UID: "fence", Generation: 1}, Spec: native.WorkloadFenceSpec()}
	control := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "os-control-sandbox", Namespace: "team", UID: "control", Generation: 1, OwnerReferences: []metav1.OwnerReference{{Kind: "Sandbox", UID: cr.GetUID()}}}, Spec: native.ControlFenceSpec("sandbox")}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cr, pod("workload"), pod("supervisor"), fence, control).Build()
	status := native.Sandbox{MainProcessInstanceID: "main", MainProcessStartedAt: 1, Revision: 1, Annotations: map[string]string{"internal.openshell.ai/compute-driver": "kubernetes", "internal.openshell.ai/compute-runtime-identity": "kubernetes://team/cr/supervisor"}}
	proof := func(r client.Reader) string {
		t.Helper()
		v, err := (&native.Observer{Reader: r}).Physical(ctx, "team", "gateway", native.Binding{ID: "sandbox", Name: "native"}, status, "workload", "supervisor")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	original := proof(reader)
	for _, tc := range []struct {
		name   string
		mutate func(client.ObjectList)
		same   bool
	}{
		{"policy list order", func(list client.ObjectList) {
			if p, ok := list.(*networkingv1.NetworkPolicyList); ok {
				slices.Reverse(p.Items)
			}
		}, true},
		{"policy metadata", func(list client.ObjectList) {
			if p, ok := list.(*networkingv1.NetworkPolicyList); ok {
				for i := range p.Items {
					p.Items[i].ResourceVersion = "changed"
				}
			}
		}, true},
		{"ancillary process status", func(list client.ObjectList) {
			if p, ok := list.(*corev1.PodList); ok {
				for i := range p.Items {
					p.Items[i].Status.ContainerStatuses[0].Started = &enabled
				}
			}
		}, true},
		{"container replacement", func(list client.ObjectList) {
			if p, ok := list.(*corev1.PodList); ok {
				p.Items[0].Status.ContainerStatuses[0].ContainerID = "containerd://replacement"
			}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			same := proof(physicalView{reader, tc.mutate}) == original
			if same != tc.same {
				t.Fatalf("same process/fence identity=%v, want %v", same, tc.same)
			}
		})
	}
}
