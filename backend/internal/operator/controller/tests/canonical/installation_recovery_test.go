// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
)

func TestForeignIdentityConflictScanIsolatesMalformedInputs(t *testing.T) {
	for _, scenario := range []string{"malformed", "disjoint", "overlap"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			r, c, dep, _, source := fixture.CanonicalPodFixture(t)
			binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			revoked, found, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked")
			if !found || revoked {
				t.Fatal("fixture must start admitted")
			}
			other := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name: "other-source", Namespace: r.Config.Namespace, UID: "other-source-uid",
				Labels:      map[string]string{fixture.IdentityConfigLabel: "true"},
				Annotations: map[string]string{kube.InstallationAnnotation: r.Config.Namespace + "/other-installation"},
			}, Data: map[string]string{"namespace": dep.Namespace, "adapter": "envoy", "identity.yaml": source.Data["identity.yaml"]}}
			if scenario == "malformed" {
				other.Data["identity.yaml"] = "[invalid"
			}
			if scenario == "disjoint" {
				other.Data["identity.yaml"] = strings.ReplaceAll(other.Data["identity.yaml"], "Deployment:agent", "Deployment:peer")
			}
			if err := c.Create(ctx, other); err != nil {
				t.Fatal(err)
			}
			before := other.DeepCopy()
			fixture.CanonicalReconcile(t, r, source.Name)
			if err := c.Get(ctx, client.ObjectKeyFromObject(other), other); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(other, before) {
				t.Fatal("foreign input was mutated")
			}
			if scenario == "malformed" {
				owner := *r
				owner.Config.Installation = "other-installation"
				fixture.CanonicalReconcile(t, &owner, other.Name)
				if err := c.Get(ctx, client.ObjectKeyFromObject(other), other); err != nil {
					t.Fatal(err)
				}
				if other.Annotations["ioc.cisco.com/phase"] != "Suspended" {
					t.Fatal("malformed input was not handled by its owner")
				}
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			revoked, found, _ = unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked")
			if !found || revoked != (scenario == "overlap") {
				t.Fatalf("unexpected gate for %s: %v", scenario, binding.Object["status"])
			}
		})
	}
}

func TestForeignSourceNameReuseRetiresOnlyPreviouslyOwnedBindings(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := fixture.CanonicalStageFixture(t)
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	binding.SetFinalizers(append(binding.GetFinalizers(), "foreign.example/keep"))
	if err := c.Update(ctx, binding); err != nil {
		t.Fatal(err)
	}
	for _, object := range []client.Object{binding, source, dep} {
		if err := c.Delete(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	foreign := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: source.Name, Namespace: source.Namespace, UID: "replacement-source",
		Labels:      map[string]string{fixture.IdentityConfigLabel: "true"},
		Annotations: map[string]string{kube.InstallationAnnotation: source.Namespace + "/other-installation"},
	}, Data: map[string]string{"namespace": dep.Namespace, "identity.yaml": "[invalid"}}
	if err := c.Create(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	before := foreign.DeepCopy()
	foreignBinding := fixture.Object(fixture.BindingGVK, dep.Namespace, "other-binding")
	foreignBinding.SetAnnotations(map[string]string{kube.SourceAnnotation: source.Name, kube.InstallationAnnotation: source.Namespace + "/other-installation"})
	if err := c.Create(ctx, foreignBinding); err != nil {
		t.Fatal(err)
	}
	beforeBinding := foreignBinding.DeepCopy()
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if fixture.Contains(binding.GetFinalizers(), fixture.Finalizer) || !fixture.Contains(binding.GetFinalizers(), "foreign.example/keep") {
		t.Fatal("owned cleanup finalizer was not released correctly")
	}
	profile := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: dep.Namespace, Name: binding.GetName() + "-profile"}}
	if err := c.Get(ctx, client.ObjectKeyFromObject(profile), profile); !apierrors.IsNotFound(err) {
		t.Fatalf("owned profile remains: %v", err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(foreign), foreign); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(foreignBinding), foreignBinding); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(foreign, before) || !reflect.DeepEqual(foreignBinding, beforeBinding) {
		t.Fatal("new installation was mutated during old installation cleanup")
	}
}

func TestLegacySHADiBindingBlocksReplacementUntilOwnershipIsVerified(t *testing.T) {
	r, _, _, _, _, _ := shadiFixture(t)
	ctx := context.Background()
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "declared-shadi", Namespace: r.Config.Namespace, UID: "recreated-source"}, Data: map[string]string{"namespace": "team"}}
	name := "ioc-shadi-" + fixture.Hash([]byte(r.Config.Installation + "|team|original-source"))[:20]
	legacy := fixture.Object(fixture.BindingGVK, "team", name)
	legacy.SetUID("original-binding")
	legacy.SetLabels(map[string]string{fixture.OwnerLabel: name})
	legacy.SetAnnotations(map[string]string{fixture.CanonicalSourceAnnotation: source.Name, fixture.ShadiCredentialEpoch: "1"})
	legacy.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": "original-source", "workloadName": source.Name, "deploymentUID": "original-source", "profileName": source.Name, "configurationHash": "pending"}
	if err := r.Create(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	before := legacy.DeepCopy()
	if _, err := fixture.ShadiRuntime(r).Binding(ctx, source); err == nil || !strings.Contains(err.Error(), "legacy SHADi binding") {
		t.Fatalf("expected incomplete migration error: %v", err)
	}
	all := &unstructured.UnstructuredList{}
	all.SetGroupVersionKind(fixture.BindingGVK.GroupVersion().WithKind("MediationBindingList"))
	if err := r.List(ctx, all, client.InNamespace("team")); err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != 1 || !reflect.DeepEqual(&all.Items[0], before) {
		t.Fatal("legacy binding changed or a replacement was created")
	}
	annotations := legacy.GetAnnotations()
	annotations[kube.InstallationAnnotation] = kube.InstallationOwner(r.Config)
	legacy.SetAnnotations(annotations)
	if err := r.Update(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	recovered, err := fixture.ShadiRuntime(r).Binding(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.GetName() != name || recovered.GetUID() != legacy.GetUID() || recovered.GetAnnotations()[fixture.ShadiCredentialEpoch] != "2" {
		t.Fatal("verified original binding was not reused")
	}
	if err := r.List(ctx, all, client.InNamespace("team")); err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != 1 {
		t.Fatal("migration created duplicate bindings")
	}
}
