// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"context"
	"reflect"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

type replaceAfterObjectReadClient struct {
	client.Client
	key     client.ObjectKey
	replace func()
}

func (c *replaceAfterObjectReadClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	err := c.Client.Get(ctx, key, obj, opts...)
	if key == c.key && c.replace != nil {
		replace := c.replace
		c.replace = nil
		replace()
	}
	return err
}

func TestOpenShellUpsertPreservesReplacementAfterOwnershipRead(t *testing.T) {
	for _, initiallyPresent := range []bool{true, false} {
		name := "owned"
		if !initiallyPresent {
			name = "absent"
		}
		t.Run(name, func(t *testing.T) {
			r, c, _, _ := fixture(t)
			ctx := context.Background()
			b := kube.Object(kube.BindingGVK, "team", "binding")
			b.SetUID("binding-uid")
			if err := c.Create(ctx, b); err != nil {
				t.Fatal(err)
			}
			desired := nativeopenshell.Deployment(b, "client", "desired-image", "generation")
			owned := desired.DeepCopy()
			owned.UID = "owned-uid"
			owned.Spec.Template.Spec.Containers[0].Image = "old-image"
			if initiallyPresent {
				if err := c.Create(ctx, owned); err != nil {
					t.Fatal(err)
				}
			}
			replacement := desired.DeepCopy()
			replacement.UID = "replacement-uid"
			replacement.Labels = map[string]string{"app": "unrelated"}
			replacement.Annotations = nil
			replacement.Spec.Template.Spec.Containers[0].Image = "unrelated-image"
			r.Client = &replaceAfterObjectReadClient{Client: c, key: client.ObjectKeyFromObject(desired), replace: func() {
				if initiallyPresent {
					if err := c.Delete(ctx, owned); err != nil {
						t.Fatal(err)
					}
				}
				if err := c.Create(ctx, replacement); err != nil {
					t.Fatal(err)
				}
				// The fake reuses resource version 1 on create; the API server does not.
				if err := c.Update(ctx, replacement); err != nil {
					t.Fatal(err)
				}
			}}
			err := r.UpsertObject(ctx, b, desired)
			if initiallyPresent && !apierrors.IsConflict(err) || !initiallyPresent && !apierrors.IsAlreadyExists(err) {
				t.Fatalf("replacement must reject stale mutation: %v", err)
			}
			current := &appsv1.Deployment{}
			if err := c.Get(ctx, client.ObjectKeyFromObject(desired), current); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(current, replacement) {
				t.Fatal("unrelated replacement was changed")
			}
			if err := r.UpsertObject(ctx, b, desired); err == nil {
				t.Fatal("retry accepted the foreign replacement")
			}
		})
	}
}
