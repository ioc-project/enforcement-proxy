// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
)

type optionalCleanupAPIClient struct {
	client.Client
	failure       error
	optionalReads int
}

func (c *optionalCleanupAPIClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if list.GetObjectKind().GroupVersionKind().Group == "networking.istio.io" || list.GetObjectKind().GroupVersionKind().Group == "extensions.istio.io" || list.GetObjectKind().GroupVersionKind().Group == "telemetry.istio.io" {
		c.optionalReads++
		if c.failure != nil {
			return c.failure
		}
		return &meta.NoKindMatchError{GroupKind: list.GetObjectKind().GroupVersionKind().GroupKind()}
	}
	return c.Client.List(ctx, list, opts...)
}

func TestRetirementWithoutOptionalIstioAPIs(t *testing.T) {
	for _, failure := range []error{nil, apierrors.NewForbidden(schema.GroupResource{Group: "networking.istio.io", Resource: "envoyfilters"}, "", errors.New("denied")), errors.New("API unavailable")} {
		name := "absent"
		if failure != nil {
			name = failure.Error()
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			r, c, dep, source := fixture.CanonicalStageFixture(t)
			binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			// Cleanup is shared with SHADi, which does not require these optional APIs.
			binding.SetAnnotations(map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", fixture.CanonicalSourceAnnotation: source.Name, fixture.ShadiCredentialEpoch: "1"})
			if err := c.Update(ctx, binding); err != nil {
				t.Fatal(err)
			}
			for _, object := range []client.Object{binding, source, dep} {
				if err := c.Delete(ctx, object); err != nil {
					t.Fatal(err)
				}
			}
			reader := &optionalCleanupAPIClient{Client: c, failure: failure}
			r.Client = reader
			_, err := r.Reconcile(ctx, identityRequest(r, source.Name))
			if failure == nil {
				if err != nil {
					t.Fatal(err)
				}
				// The core NetworkPolicy API is mandatory; only the Istio APIs are optional.
				if reader.optionalReads != len(fixture.ResourceGVKs)-1 {
					t.Fatal("not all optional APIs checked")
				}
				if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); !apierrors.IsNotFound(err) {
					t.Fatal("binding remained terminating", err)
				}
			} else {
				if err == nil {
					t.Fatal("cleanup hid a real API failure")
				}
				if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
					t.Fatal("guard removed on failed cleanup", err)
				}
				if !fixture.Contains(binding.GetFinalizers(), fixture.Finalizer) {
					t.Fatal("finalizer lost on failed read")
				}
			}
		})
	}
}

func TestRetirementRetainsOrphanAfterReplicaSetDisappears(t *testing.T) {
	ctx := context.Background()
	r, c, dep, pod, source := fixture.CanonicalPodFixture(t)
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: dep.Namespace}}
	pod.Labels = nil
	if err := c.Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	for _, object := range []client.Object{binding, source, dep, rs} {
		if err := c.Delete(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal("guard removed with unresolved application Pod", err)
	}
	if !fixture.Contains(binding.GetFinalizers(), fixture.Finalizer) {
		t.Fatal("guard finalizer lost")
	}
	profile := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: binding.GetName() + "-profile", Namespace: dep.Namespace}}
	if err := c.Get(ctx, client.ObjectKeyFromObject(profile), profile); err != nil {
		t.Fatal("guard profile removed with orphan present", err)
	}
	if err := c.Delete(ctx, pod); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); !apierrors.IsNotFound(err) {
		t.Fatal("cleanup failed after orphan disappeared", err)
	}
}

func TestRetirementAllowsResolvedUnrelatedPod(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := fixture.CanonicalStageFixture(t)
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "other-rs", Namespace: dep.Namespace, UID: "other-rs-uid", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: "other-owner"}}}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "other-pod", Namespace: dep.Namespace, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", UID: rs.UID, Name: rs.Name}}}}
	for _, object := range []client.Object{rs, pod} {
		if err := c.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	for _, object := range []client.Object{binding, source, dep} {
		if err := c.Delete(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); !apierrors.IsNotFound(err) {
		t.Fatal("unrelated resolved Pod blocked cleanup", err)
	}
}

// Keep every lifecycle reproduction at the public controller entry point.
func identityRequest(r *fixture.Reconciler, name string) ctrl.Request {
	return ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: fixture.IdentityRequestPrefix + name}}
}
