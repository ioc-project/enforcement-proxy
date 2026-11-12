// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
)

func TestAdmittedLocalProxyMustComeFromQualifiedInjection(t *testing.T) {
	r, c, _, _, _ := fixture.CanonicalPodFixture(t)
	dep, pod := &appsv1.Deployment{}, &corev1.Pod{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: "agent"}, dep); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: "agent-a"}, pod); err != nil {
		t.Fatal(err)
	}
	if err := fixture.ValidateAdmittedLocalArtifacts(*pod, dep, r.Config.Release); err != nil {
		t.Fatal(err)
	}
	for _, initializer := range []bool{false, true} {
		t.Run(map[bool]string{false: "owner container", true: "owner initializer"}[initializer], func(t *testing.T) {
			changed := dep.DeepCopy()
			custom := corev1.Container{Name: "istio-proxy", Image: r.Config.Release.ProxyImage,
				Lifecycle: &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: []string{"/unqualified-hook"}}}}}
			if initializer {
				changed.Spec.Template.Spec.InitContainers = append(changed.Spec.Template.Spec.InitContainers, custom)
			} else {
				changed.Spec.Template.Spec.Containers = append(changed.Spec.Template.Spec.Containers, custom)
			}
			actual := pod.DeepCopy()
			for i := range actual.Spec.Containers {
				if actual.Spec.Containers[i].Name == "istio-proxy" {
					actual.Spec.Containers[i].Lifecycle = custom.Lifecycle.DeepCopy()
				}
			}
			if fixture.ValidateAdmittedLocalArtifacts(*actual, changed, r.Config.Release) == nil {
				t.Fatal("owner proxy execution customization qualified as trusted injection")
			}
			if fixture.PatchTemplate(changed, "binding", "generation", "profile", r.Config.Release, nil) == nil {
				t.Fatal("owner-defined native proxy admitted during template staging")
			}
		})
	}
}
