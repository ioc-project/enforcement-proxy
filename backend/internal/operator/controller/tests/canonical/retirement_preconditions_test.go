// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
)

type retirementPreconditionClient struct {
	client.Client
	target   client.ObjectKey
	omit     string
	onDelete func(context.Context, client.Object, ...client.DeleteOption) error
}

func (c *retirementPreconditionClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if err := c.Client.List(ctx, list, opts...); err != nil {
		return err
	}
	if objects, ok := list.(*unstructured.UnstructuredList); ok {
		for i := range objects.Items {
			object := &objects.Items[i]
			if client.ObjectKeyFromObject(object) == c.target {
				switch c.omit {
				case "missing-uid":
					object.SetUID("")
				case "missing-version":
					object.SetResourceVersion("")
				}
			}
		}
	}
	return nil
}

func (c *retirementPreconditionClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	if client.ObjectKeyFromObject(obj) == c.target {
		return c.onDelete(ctx, obj, opts...)
	}
	return c.Client.Delete(ctx, obj, opts...)
}

func TestCanonicalRetirementDeletesOnlyListedResourceVersion(t *testing.T) {
	gvks := append(append([]schema.GroupVersionKind{}, fixture.ResourceGVKs...), corev1.SchemeGroupVersion.WithKind("ConfigMap"))
	for _, gvk := range gvks {
		for _, mode := range []string{"replacement", "relabel", "unchanged", "disappeared", "missing-uid", "missing-version"} {
			t.Run(gvk.Kind+"/"+mode, func(t *testing.T) {
				ctx := context.Background()
				r, c, dep, source := fixture.CanonicalStageFixture(t)
				binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
				target := fixture.Object(gvk, dep.Namespace, "retirement-target")
				target.SetUID("listed-uid")
				target.SetLabels(map[string]string{fixture.OwnerLabel: binding.GetName()})
				if err := c.Create(ctx, target); err != nil {
					t.Fatal(err)
				}
				for _, object := range []client.Object{binding, source, dep} {
					if err := c.Delete(ctx, object); err != nil {
						t.Fatal(err)
					}
				}
				deleteCalls := 0
				var survivor *unstructured.Unstructured
				r.Client = &retirementPreconditionClient{Client: c, target: client.ObjectKeyFromObject(target), omit: mode, onDelete: func(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
					deleteCalls++
					options := (&client.DeleteOptions{}).ApplyOptions(opts)
					preconditions := options.Preconditions
					if preconditions == nil || preconditions.UID == nil || *preconditions.UID != target.GetUID() || preconditions.ResourceVersion == nil || *preconditions.ResourceVersion != target.GetResourceVersion() {
						t.Fatal("delete did not fence the exact listed UID and resource version")
					}
					switch mode {
					case "replacement", "disappeared":
						if err := c.Delete(ctx, target); err != nil {
							t.Fatal(err)
						}
						if mode == "replacement" {
							survivor = target.DeepCopy()
							survivor.SetUID("replacement-uid")
							survivor.SetResourceVersion("")
							survivor.SetLabels(map[string]string{"app": "unrelated"})
							if err := c.Create(ctx, survivor); err != nil {
								t.Fatal(err)
							}
							if err := c.Get(ctx, client.ObjectKeyFromObject(survivor), survivor); err != nil {
								t.Fatal(err)
							}
							// The fake checks only resourceVersion, and reuses it on
							// creation. Model the API server's additional UID check.
							if *preconditions.UID != survivor.GetUID() {
								return apierrors.NewConflict(schema.GroupResource{Group: gvk.Group, Resource: gvk.Kind}, obj.GetName(), errors.New("UID precondition failed"))
							}
						}
					case "relabel":
						survivor = target.DeepCopy()
						survivor.SetLabels(map[string]string{"app": "unrelated"})
						if err := c.Update(ctx, survivor); err != nil {
							t.Fatal(err)
						}
						if err := c.Get(ctx, client.ObjectKeyFromObject(survivor), survivor); err != nil {
							t.Fatal(err)
						}
					}
					return c.Delete(ctx, obj, opts...)
				}}
				_, err := r.Reconcile(ctx, identityRequest(r, source.Name))
				blocked := mode == "replacement" || mode == "relabel" || strings.HasPrefix(mode, "missing-")
				if blocked {
					if err == nil {
						t.Fatal("unsafe retirement succeeded")
					}
					if strings.HasPrefix(mode, "missing-") {
						if deleteCalls != 0 || !strings.Contains(err.Error(), "lacks UID or resource version") {
							t.Fatal("missing metadata did not stop deletion", err)
						}
					} else if !apierrors.IsConflict(err) {
						t.Fatal("changed object must conflict", err)
					}
					if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil || !fixture.Contains(binding.GetFinalizers(), fixture.Finalizer) {
						t.Fatal("failed cleanup lost its finalizer", err)
					}
					current := fixture.Object(gvk, target.GetNamespace(), target.GetName())
					if err := c.Get(ctx, client.ObjectKeyFromObject(target), current); err != nil {
						t.Fatal("replacement or unverified resource was deleted", err)
					}
					if survivor != nil && !reflect.DeepEqual(current, survivor) {
						t.Fatal("concurrent resource edit was lost")
					}
					if survivor != nil {
						fixture.CanonicalReconcile(t, r, source.Name)
						if err := c.Get(ctx, client.ObjectKeyFromObject(target), current); err != nil || !reflect.DeepEqual(current, survivor) {
							t.Fatal("retry changed the now-unrelated resource", err)
						}
						if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); !apierrors.IsNotFound(err) {
							t.Fatal("retry did not finish cleanup", err)
						}
					}
				} else {
					if err != nil || deleteCalls != 1 {
						t.Fatal("safe retirement failed", err)
					}
					if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); !apierrors.IsNotFound(err) {
						t.Fatal("completed cleanup retained the binding", err)
					}
				}
			})
		}
	}
}
