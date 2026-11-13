// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package native_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
)

func TestOpenShellPhysicalPodRequiresExactNativeOwnerAndImage(t *testing.T) {
	disabled := false
	enabled := true
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "native", UID: "physical-uid", Labels: map[string]string{"openshell.ai/boundary-role": "workload", "openshell.ai/boundary-pair": "sandbox"}, Annotations: map[string]string{"openshell.ai/sandbox-id": "sandbox"}, OwnerReferences: []metav1.OwnerReference{{APIVersion: "agents.x-k8s.io/v1beta1", Kind: "Sandbox", Name: "default--native", UID: "cr-uid", Controller: &enabled}}}, Spec: corev1.PodSpec{AutomountServiceAccountToken: &disabled, Containers: []corev1.Container{{Name: "agent", Image: "app@sha256:expected", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, RunAsNonRoot: &enabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", ImageID: "containerd://sha256:expected", ContainerID: "containerd://id", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}}
	check := func(p corev1.Pod) error {
		return native.ValidatePod(p, types.UID("cr-uid"), "default--native", "sandbox", "workload", "app@sha256:expected")
	}
	if err := check(pod); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*corev1.Pod){func(p *corev1.Pod) { p.OwnerReferences[0].UID = "other" }, func(p *corev1.Pod) { p.Spec.Containers[0].SecurityContext.Privileged = &enabled }, func(p *corev1.Pod) { p.Spec.Containers[0].Image = "foreign" }, func(p *corev1.Pod) { p.Status.ContainerStatuses[0].RestartCount = 1 }, func(p *corev1.Pod) { p.Spec.HostNetwork = true }, func(p *corev1.Pod) {
		p.Spec.Containers = append(p.Spec.Containers, corev1.Container{Name: "sidecar", Image: "foreign"})
	}} {
		next := pod.DeepCopy()
		change(next)
		if err := check(*next); err == nil {
			t.Fatal("unqualified native Pod accepted")
		}
	}
}
