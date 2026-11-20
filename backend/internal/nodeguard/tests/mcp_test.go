// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard_test

import (
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestPodPolicyAdmitsOnlyAdministratorQualifiedMCPLoader(t *testing.T) {
	guardImage := "fixture/guard@sha256:" + strings.Repeat("a", 64)
	mcpImage := "fixture/mcp-guard@sha256:" + strings.Repeat("b", 64)
	public := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	wait, receipt, err := nodeguard.Startup(guardImage, public, "envoy")
	if err != nil {
		t.Fatal(err)
	}
	helper, installer, volumes, err := nodeguard.Transport(guardImage, public)
	if err != nil {
		t.Fatal(err)
	}
	no, zero := false, int64(0)
	loader := corev1.Container{
		Name: "mcp-ingress-guard", Image: mcpImage,
		SecurityContext: &corev1.SecurityContext{
			RunAsUser: &zero, RunAsNonRoot: &no, AllowPrivilegeEscalation: &no,
			Capabilities:    &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"NET_ADMIN", "BPF"}},
			SeccompProfile:  &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined},
			AppArmorProfile: &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeUnconfined},
		},
	}
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{UID: types.UID("uid"), Annotations: map[string]string{nodeguard.ModeAnnotation: "envoy", nodeguard.GenerationAnnotation: "hash"}},
		Spec: corev1.PodSpec{NodeName: "node",
			Containers:     []corev1.Container{{Name: "app", Image: "app", SecurityContext: secure(10001)}, {Name: "istio-proxy", Image: "qualified-proxy", SecurityContext: secure(1337)}, helper},
			InitContainers: []corev1.Container{wait, installer, loader}, Volumes: append(volumes, receipt),
		},
	}
	for _, test := range []struct {
		name    string
		mutate  func(*corev1.Pod, *[]string)
		allowed bool
	}{
		{name: "qualified loader", allowed: true},
		{name: "image not installed by administrator", mutate: func(_ *corev1.Pod, installers *[]string) { *installers = []string{guardImage} }},
		{name: "mutable image even when allowlisted", mutate: func(p *corev1.Pod, installers *[]string) {
			p.Spec.InitContainers[2].Image = "guard:latest"
			*installers = append(*installers, "guard:latest")
		}},
		{name: "regular application container", mutate: func(p *corev1.Pod, _ *[]string) {
			p.Spec.Containers = append(p.Spec.Containers, p.Spec.InitContainers[2])
			p.Spec.InitContainers = p.Spec.InitContainers[:2]
		}},
		{name: "different init name", mutate: func(p *corev1.Pod, _ *[]string) { p.Spec.InitContainers[2].Name = "application-init" }},
		{name: "before startup barrier", mutate: func(p *corev1.Pod, _ *[]string) {
			p.Spec.InitContainers[0], p.Spec.InitContainers[2] = p.Spec.InitContainers[2], p.Spec.InitContainers[0]
		}},
		{name: "rewritten command", mutate: func(p *corev1.Pod, _ *[]string) { p.Spec.InitContainers[2].Command = []string{"/bin/sh"} }},
		{name: "rewritten arguments", mutate: func(p *corev1.Pod, _ *[]string) { p.Spec.InitContainers[2].Args = []string{"unqualified"} }},
		{name: "environment override", mutate: func(p *corev1.Pod, _ *[]string) {
			p.Spec.InitContainers[2].Env = []corev1.EnvVar{{Name: "LD_PRELOAD", Value: "unqualified"}}
		}},
		{name: "mounted state", mutate: func(p *corev1.Pod, _ *[]string) {
			p.Spec.InitContainers[2].VolumeMounts = []corev1.VolumeMount{{Name: nodeguard.ControlVolume, MountPath: "/control"}}
		}},
		{name: "additional capability", mutate: func(p *corev1.Pod, _ *[]string) {
			p.Spec.InitContainers[2].SecurityContext.Capabilities.Add = append(p.Spec.InitContainers[2].SecurityContext.Capabilities.Add, "SYS_ADMIN")
		}},
		{name: "lifecycle command", mutate: func(p *corev1.Pod, _ *[]string) {
			p.Spec.InitContainers[2].Lifecycle = &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: []string{"unqualified"}}}}
		}},
		{name: "restartable sidecar", mutate: func(p *corev1.Pod, _ *[]string) {
			always := corev1.ContainerRestartPolicyAlways
			p.Spec.InitContainers[2].RestartPolicy = &always
		}},
		{name: "exec probe", mutate: func(p *corev1.Pod, _ *[]string) {
			p.Spec.InitContainers[2].StartupProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"unqualified"}}}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			candidate := pod.DeepCopy()
			installers := []string{guardImage, mcpImage}
			if test.mutate != nil {
				test.mutate(candidate, &installers)
			}
			_, err := nodeguard.PodPolicy(*candidate, nil, []string{"qualified-proxy"}, installers, guardImage)
			if (err == nil) != test.allowed {
				t.Fatalf("allowed=%v, error=%v", test.allowed, err)
			}
		})
	}
}
