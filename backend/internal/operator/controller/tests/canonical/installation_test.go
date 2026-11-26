// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/watches"
)

func TestInstallationsCannotReconcileEachOthersIdentitiesOrBindings(t *testing.T) {
	for _, namespace := range []string{"team", "other-team"} {
		t.Run(namespace, func(t *testing.T) {
			ctx := context.Background()
			a, c, dep, sourceA := fixture.CanonicalStageFixture(t)
			b := *a
			b.Config.Installation = "other-installation"
			b.Config.WorkloadNamespaces = []string{namespace}
			sourceB := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name: "other-source", Namespace: b.Config.Namespace, UID: "other-source-uid",
				Labels:      map[string]string{fixture.IdentityConfigLabel: "true"},
				Annotations: map[string]string{kube.InstallationAnnotation: kube.InstallationOwner(b.Config)},
			}, Data: map[string]string{"namespace": namespace, "adapter": "envoy", "identity.yaml": "mas_id: other-mas\nworkloads: []\n"}}
			if err := c.Create(ctx, sourceB); err != nil {
				t.Fatal(err)
			}
			fixture.CanonicalReconcile(t, &b, sourceB.Name)
			binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(sourceA.Name, dep.Name))
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			for _, object := range []client.Object{sourceA, sourceB, binding} {
				if err := c.Get(ctx, client.ObjectKeyFromObject(object), object); err != nil {
					t.Fatal(err)
				}
			}
			beforeA, beforeB, beforeBinding := sourceA.DeepCopy(), sourceB.DeepCopy(), binding.DeepCopy()
			for range 3 {
				fixture.CanonicalReconcile(t, a, sourceB.Name)
				fixture.CanonicalReconcile(t, &b, sourceA.Name)
			}
			for _, pair := range [][2]client.Object{{sourceA, beforeA}, {sourceB, beforeB}, {binding, beforeBinding}} {
				if err := c.Get(ctx, client.ObjectKeyFromObject(pair[0]), pair[0]); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(pair[0], pair[1]) {
					t.Fatalf("foreign reconciliation changed %s", pair[0].GetName())
				}
			}
			requests := (&watches.Mapper{Reader: c, Config: b.Config}).Requests(ctx, sourceA)
			for _, request := range requests {
				if request.Name != fixture.IdentityRequestPrefix+sourceB.Name {
					t.Fatalf("foreign watch request: %v", request)
				}
			}
			if err := c.Delete(ctx, sourceA); err != nil {
				t.Fatal(err)
			}
			fixture.CanonicalReconcile(t, &b, sourceA.Name)
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(binding, beforeBinding) {
				t.Fatal("foreign operator retired binding after source deletion")
			}
			fixture.CanonicalReconcile(t, a, sourceA.Name)
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			if reflect.DeepEqual(binding, beforeBinding) {
				t.Fatal("owning operator did not retire its binding")
			}
		})
	}
}

func TestUnownedIdentityIsIgnoredAndBindingCollisionIsNotAdopted(t *testing.T) {
	ctx := context.Background()
	t.Run("unowned source", func(t *testing.T) {
		r, c, dep, source := fixture.CanonicalInputFixture(t)
		delete(source.Annotations, kube.InstallationAnnotation)
		if err := c.Update(ctx, source); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, client.ObjectKeyFromObject(source), source); err != nil {
			t.Fatal(err)
		}
		before := source.DeepCopy()
		fixture.CanonicalReconcile(t, r, source.Name)
		if err := c.Get(ctx, client.ObjectKeyFromObject(source), source); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(source, before) {
			t.Fatal("unowned source was mutated")
		}
		binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
		if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); !apierrors.IsNotFound(err) {
			t.Fatalf("unowned source created binding: %v", err)
		}
	})
	for _, owner := range []string{"", "operator/someone-else"} {
		t.Run("binding owner="+owner, func(t *testing.T) {
			r, c, dep, source := fixture.CanonicalStageFixture(t)
			binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			annotations := binding.GetAnnotations()
			annotations[kube.InstallationAnnotation] = owner
			binding.SetAnnotations(annotations)
			if err := c.Update(ctx, binding); err != nil {
				t.Fatal(err)
			}
			before := binding.DeepCopy()
			_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(source)})
			if err == nil {
				t.Fatal("expected an ownership conflict")
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(binding, before) {
				t.Fatal("foreign or unowned binding was mutated")
			}
		})
	}
}
