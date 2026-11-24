// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard_test

import (
	nodeguard "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"testing"
)

func secure(uid int64) *corev1.SecurityContext {
	yes, no := true, false
	return &corev1.SecurityContext{RunAsUser: &uid, RunAsNonRoot: &yes, AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
}
func TestPodCannotNominateItsOwnTrustedProcess(t *testing.T) {
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: types.UID("uid"), Annotations: map[string]string{nodeguard.ModeAnnotation: "envoy", nodeguard.GenerationAnnotation: "hash"}}, Spec: corev1.PodSpec{NodeName: "node", Containers: []corev1.Container{{Name: "app", Image: "app", SecurityContext: secure(10001)}, {Name: "istio-proxy", Image: "qualified-proxy", SecurityContext: secure(1337)}}}}
	if _, err := nodeguard.PodPolicy(pod, nil, []string{"qualified-proxy"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*corev1.Pod){func(p *corev1.Pod) { p.Spec.Containers[0].SecurityContext = secure(1337) }, func(p *corev1.Pod) { p.Spec.Containers[1].Image = "untrusted-proxy" }, func(p *corev1.Pod) { p.Spec.HostNetwork = true }, func(p *corev1.Pod) { no := false; p.Spec.HostUsers = &no }, func(p *corev1.Pod) {
		p.Spec.Containers[0].SecurityContext.Capabilities.Add = []corev1.Capability{"NET_RAW"}
	}, func(p *corev1.Pod) { p.Spec.Containers[0].SecurityContext.AllowPrivilegeEscalation = nil }} {
		changed := pod.DeepCopy()
		mutate(changed)
		if _, err := nodeguard.PodPolicy(*changed, nil, []string{"qualified-proxy"}, nil); err == nil {
			t.Fatal("unsafe process accepted")
		}
	}
}

func TestPodPolicyAllowsOnlyExactTrustedStartupBarrier(t *testing.T) {
	image := "fixture/guard@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	public := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	wait, receipt, err := nodeguard.Startup(image, public, "envoy")
	if err != nil {
		t.Fatal(err)
	}
	helper, installer, volumes, err := nodeguard.Transport(image, public)
	if err != nil {
		t.Fatal(err)
	}
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: types.UID("uid"), Annotations: map[string]string{nodeguard.ModeAnnotation: "envoy", nodeguard.GenerationAnnotation: "hash"}}, Spec: corev1.PodSpec{NodeName: "node", Containers: []corev1.Container{{Name: "app", Image: "app", SecurityContext: secure(10001)}, {Name: "istio-proxy", Image: "qualified-proxy", SecurityContext: secure(1337)}, helper}, InitContainers: []corev1.Container{wait, installer}, Volumes: append(volumes, receipt)}}
	if _, err := nodeguard.PodPolicy(pod, nil, []string{"qualified-proxy"}, []string{image}, image); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*corev1.Pod){func(p *corev1.Pod) { p.Spec.InitContainers[0].Command = []string{"untrusted"} }, func(p *corev1.Pod) { p.Spec.InitContainers[0].VolumeMounts[0].ReadOnly = false }, func(p *corev1.Pod) { p.Spec.Containers[0].VolumeMounts = wait.VolumeMounts }} {
		changed := pod.DeepCopy()
		mutate(changed)
		if _, err := nodeguard.PodPolicy(*changed, nil, []string{"qualified-proxy"}, []string{image}, image); err == nil {
			t.Fatal("altered startup or application receipt mount accepted")
		}
	}
}
