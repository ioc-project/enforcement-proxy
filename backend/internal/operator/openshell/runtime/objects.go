// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
)

func (r *Runtime) CheckOwned(ctx context.Context, b *unstructured.Unstructured, obj client.Object) error {
	existing := obj.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), existing)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return checkOwned(b, existing)
}

func checkOwned(b *unstructured.Unstructured, existing client.Object) error {
	if existing.GetLabels()[kube.OwnerLabel] != b.GetName() || existing.GetAnnotations()[nativeopenshell.BindingUIDAnnotation] != string(b.GetUID()) {
		return fmt.Errorf("OpenShell generated resource ownership collision")
	}
	return nil
}

func (r *Runtime) UpsertObject(ctx context.Context, b *unstructured.Unstructured, obj client.Object) error {
	existing := obj.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), existing)
	if apierrors.IsNotFound(err) {
		switch obj.(type) {
		case *appsv1.Deployment, *corev1.Service:
			if err := r.revokeMutation(ctx, b); err != nil {
				return err
			}
		}
		return r.Create(ctx, obj)
	}
	if err != nil {
		return err
	}
	// Ownership must describe the exact snapshot used by the optimistic patch.
	if err := checkOwned(b, existing); err != nil {
		return err
	}
	before := existing.DeepCopyObject().(client.Object)
	runtimeMutation := false
	switch current := existing.(type) {
	case *corev1.ConfigMap:
		desired := obj.(*corev1.ConfigMap)
		if current.Immutable == nil || !*current.Immutable || !reflect.DeepEqual(current.Data, desired.Data) {
			return fmt.Errorf("immutable OpenShell configuration drift")
		}
	case *corev1.Secret:
		desired := obj.(*corev1.Secret)
		if current.Immutable == nil || !*current.Immutable || !reflect.DeepEqual(current.Data, desired.Data) {
			return fmt.Errorf("immutable OpenShell file drift")
		}
	case *appsv1.Deployment:
		desired := obj.(*appsv1.Deployment)
		if !nativeopenshell.DeploymentSpecMatches(current.Spec, desired.Spec) {
			current.Spec = desired.Spec
			runtimeMutation = true
		}
	case *corev1.Service:
		desired := obj.(*corev1.Service)
		if !nativeopenshell.ServiceSpecMatches(current.Spec, desired.Spec) {
			current.Spec.Selector = desired.Spec.Selector
			current.Spec.Ports = desired.Spec.Ports
			runtimeMutation = true
		}
	case *rbacv1.Role:
		if !reflect.DeepEqual(current.Rules, obj.(*rbacv1.Role).Rules) {
			return fmt.Errorf("OpenShell runtime Role drift")
		}
	case *rbacv1.RoleBinding:
		desired := obj.(*rbacv1.RoleBinding)
		if !reflect.DeepEqual(current.Subjects, desired.Subjects) || !reflect.DeepEqual(current.RoleRef, desired.RoleRef) {
			return fmt.Errorf("OpenShell runtime RoleBinding drift")
		}
	case *corev1.ServiceAccount:
		if current.AutomountServiceAccountToken == nil || *current.AutomountServiceAccountToken || len(current.ImagePullSecrets) != 0 {
			return fmt.Errorf("OpenShell client ServiceAccount drift")
		}
	case *corev1.PersistentVolumeClaim:
		if !reflect.DeepEqual(current.Spec.AccessModes, obj.(*corev1.PersistentVolumeClaim).Spec.AccessModes) {
			return fmt.Errorf("OpenShell lifecycle storage drift")
		}
	}
	a, _ := json.Marshal(existing)
	z, _ := json.Marshal(before)
	if bytes.Equal(a, z) {
		return nil
	}
	if runtimeMutation {
		if err := r.revokeMutation(ctx, b); err != nil {
			return err
		}
	}
	return r.Patch(ctx, existing, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}

// A generated runtime may change within the same source generation after native
// drift or new UUID publication. Revoke its live grant before patching code,
// credentials, routing or registry references; refresh the caller's status/RV.
func (r *Runtime) revokeMutation(ctx context.Context, b *unstructured.Unstructured) error {
	current := kube.Object(kube.BindingGVK, b.GetNamespace(), b.GetName())
	if err := r.Get(ctx, client.ObjectKeyFromObject(b), current); err != nil {
		return err
	}
	if current.GetUID() != b.GetUID() {
		return fmt.Errorf("OpenShell binding changed before runtime mutation")
	}
	expected, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
	actual, _, _ := unstructured.NestedString(current.Object, "spec", "configurationHash")
	if actual != expected {
		return fmt.Errorf("OpenShell generation changed before runtime mutation")
	}
	*b = *current
	revoked, found, err := unstructured.NestedBool(b.Object, "status", "runtimeGate", "revoked")
	if err != nil {
		return fmt.Errorf("OpenShell activation state is invalid")
	}
	if found && !revoked {
		return r.Revoke(ctx, b, "Updating")
	}
	return nil
}
