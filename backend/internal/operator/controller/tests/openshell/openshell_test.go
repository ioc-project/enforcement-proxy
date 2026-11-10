// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"fmt"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
)

type openShellMutationClient struct {
	client.Client
	binding client.ObjectKey
	patches int
}

func (c *openShellMutationClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	switch obj.(type) {
	case *appsv1.Deployment, *corev1.Service:
		b := fixture.Object(fixture.BindingGVK, c.binding.Namespace, c.binding.Name)
		if err := c.Client.Get(ctx, c.binding, b); err != nil {
			return err
		}
		revoked, found, _ := unstructured.NestedBool(b.Object, "status", "runtimeGate", "revoked")
		if !found || !revoked {
			return fmt.Errorf("runtime patched before active grant revoked")
		}
		c.patches++
	}
	return c.Client.Patch(ctx, obj, patch, opts...)
}

func TestOpenShellGeneratedServiceRevokesBeforeRouteMutation(t *testing.T) {
	r, c, _, _ := fixture.Fixture(t)
	ctx := context.Background()
	r.Config.Installation = "installation"
	b := fixture.Object(fixture.BindingGVK, "team", "binding")
	b.SetUID("binding-uid")
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	b.Object["status"] = map[string]interface{}{"runtimeGate": map[string]interface{}{"revision": int64(1), "revoked": false}, "phase": "Active"}
	if err := c.Status().Update(ctx, b); err != nil {
		t.Fatal(err)
	}
	current := fixture.OpenShellService(b, "client", []corev1.ServicePort{{Port: 8080, TargetPort: intstr.FromInt(8080)}})
	if err := c.Create(ctx, current); err != nil {
		t.Fatal(err)
	}
	observer := &openShellMutationClient{Client: c, binding: client.ObjectKeyFromObject(b)}
	r.Client = observer
	desired := current.DeepCopy()
	desired.Spec.Ports[0].TargetPort = intstr.FromInt(9090)
	if err := fixture.OpenShellRuntime(r).UpsertObject(ctx, b, desired); err != nil {
		t.Fatal(err)
	}
	if observer.patches != 1 {
		t.Fatal("forward route change was not applied")
	}
}

func TestOpenShellGeneratedDeploymentRevokesBeforeRuntimeMutation(t *testing.T) {
	r, c, _, _ := fixture.Fixture(t)
	ctx := context.Background()
	r.Config.Installation = "installation"
	b := fixture.Object(fixture.BindingGVK, "team", "binding")
	b.SetUID("binding-uid")
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	b.Object["status"] = map[string]interface{}{"runtimeGate": map[string]interface{}{"revision": int64(1), "revoked": false}, "phase": "Active"}
	if err := c.Status().Update(ctx, b); err != nil {
		t.Fatal(err)
	}
	current := fixture.OpenShellDeployment(b, "client", "old-image", "generation")
	if err := c.Create(ctx, current); err != nil {
		t.Fatal(err)
	}
	observer := &openShellMutationClient{Client: c, binding: client.ObjectKeyFromObject(b)}
	r.Client = observer
	desired := current.DeepCopy()
	desired.Spec.Template.Spec.Containers[0].Image = "new-image"
	if err := fixture.OpenShellRuntime(r).UpsertObject(ctx, b, desired); err != nil {
		t.Fatal(err)
	}
	if observer.patches != 1 {
		t.Fatal("runtime image change was not applied")
	}
	if phase, _, _ := unstructured.NestedString(b.Object, "status", "phase"); phase != "Updating" {
		t.Fatal("caller binding status not refreshed after revocation")
	}
}
