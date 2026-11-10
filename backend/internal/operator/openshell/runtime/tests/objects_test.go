// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
)

func TestOpenShellGeneratedDeploymentIgnoresAPIDefaults(t *testing.T) {
	r, c, _, _ := fixture(t)
	ctx := context.Background()
	b := kube.Object(kube.BindingGVK, "team", "binding")
	b.SetUID("binding-uid")
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	desired := nativeopenshell.Deployment(b, "client", "native-image", "generation")
	actual := desired.DeepCopy()
	actual.Spec.Template.Spec.Containers[0].TerminationMessagePath = corev1.TerminationMessagePathDefault
	actual.Spec.Template.Spec.Containers[0].TerminationMessagePolicy = corev1.TerminationMessageReadFile
	actual.Spec.Template.Spec.RestartPolicy = corev1.RestartPolicyAlways
	actual.Spec.Template.Spec.DNSPolicy = corev1.DNSClusterFirst
	if err := c.Create(ctx, actual); err != nil {
		t.Fatal(err)
	}
	observed := &appsv1.Deployment{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(actual), observed); err != nil {
		t.Fatal(err)
	}
	version := observed.ResourceVersion
	if err := r.UpsertObject(ctx, b, desired); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(actual), observed); err != nil {
		t.Fatal(err)
	}
	if observed.ResourceVersion != version {
		t.Fatal("API-defaulted native Deployment patched on every reconciliation")
	}
}
