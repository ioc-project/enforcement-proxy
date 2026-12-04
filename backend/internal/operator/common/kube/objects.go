// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package kube

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
)

func ValidatePodOwner(ctx context.Context, reader client.Reader, pod corev1.Pod, dep *appsv1.Deployment) error {
	owner := pod.GetOwnerReferences()
	if len(owner) != 1 || owner[0].Controller == nil || !*owner[0].Controller || owner[0].Kind != "ReplicaSet" {
		return fmt.Errorf("approved Pod owner is not ReplicaSet")
	}
	rs := &appsv1.ReplicaSet{}
	if err := reader.Get(ctx, types.NamespacedName{Namespace: pod.Namespace, Name: owner[0].Name}, rs); err != nil {
		return err
	}
	owners := rs.GetOwnerReferences()
	if rs.UID != owner[0].UID || len(owners) != 1 || owners[0].UID != dep.UID || owners[0].Kind != "Deployment" || owners[0].Controller == nil || !*owners[0].Controller {
		return fmt.Errorf("approved Pod belongs to another Deployment")
	}
	return nil
}

func ListBindings(ctx context.Context, reader client.Reader, config common.Config, source string) ([]unstructured.Unstructured, error) {
	var result []unstructured.Unstructured
	for _, namespace := range config.WorkloadNamespaces {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(BindingGVK.GroupVersion().WithKind("MediationBindingList"))
		if err := reader.List(ctx, list, client.InNamespace(namespace)); err != nil {
			return nil, err
		}
		for _, binding := range list.Items {
			annotations := binding.GetAnnotations()
			masName, _, _ := unstructured.NestedString(binding.Object, "spec", "masName")
			if annotations[SourceAnnotation] == source || masName == source {
				// Retain only a tombstone check for the removed adapter. Its host
				// custody cannot be retired or adopted through the Envoy lifecycle.
				legacy := annotations["ioc.cisco.com/shadi-credential-epoch"] != "" || strings.HasPrefix(binding.GetName(), "ioc-shadi-")
				if legacy && (OwnedByInstallation(&binding, config) || annotations[InstallationAnnotation] == "") {
					return nil, fmt.Errorf("legacy SHADi binding %s/%s requires explicit retirement or migration", binding.GetNamespace(), binding.GetName())
				}
			}
			if binding.GetAnnotations()[SourceAnnotation] == source && OwnedByInstallation(&binding, config) {
				result = append(result, binding)
			}
		}
	}
	return result, nil
}

func UpsertAdapterObject(ctx context.Context, store client.Client, desired client.Object, binding string) error {
	existing := desired.DeepCopyObject().(client.Object)
	err := store.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	if apierrors.IsNotFound(err) {
		return store.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if existing.GetLabels()[OwnerLabel] != binding {
		return fmt.Errorf("adapter resource ownership collision")
	}
	before := existing.DeepCopyObject().(client.Object)
	switch value := existing.(type) {
	case *appsv1.Deployment:
		value.Spec = desired.(*appsv1.Deployment).Spec
	case *corev1.Service:
		d := desired.(*corev1.Service)
		value.Spec.Selector = d.Spec.Selector
		value.Spec.Ports = d.Spec.Ports
	case *corev1.Secret:
		if !reflect.DeepEqual(value.Data, desired.(*corev1.Secret).Data) {
			return fmt.Errorf("immutable adapter credential drift")
		}
	case *corev1.ConfigMap:
		if !reflect.DeepEqual(value.Data, desired.(*corev1.ConfigMap).Data) {
			return fmt.Errorf("immutable adapter configuration drift")
		}
	case *networkingv1.NetworkPolicy:
		value.Spec = desired.(*networkingv1.NetworkPolicy).Spec
	}
	if reflect.DeepEqual(existing, before) {
		return nil
	}
	return store.Patch(ctx, existing, client.MergeFrom(before))
}

func EnsureRuntimeAccess(ctx context.Context, r client.Client, dep *appsv1.Deployment, binding string) error {
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" || sa == "default" {
		return common.DiagnosticError("canonical adoption requires a dedicated non-default ServiceAccount")
	}
	deps := &appsv1.DeploymentList{}
	if err := r.List(ctx, deps, client.InNamespace(dep.Namespace)); err != nil {
		return err
	}
	for _, other := range deps.Items {
		if other.Name != dep.Name && other.Spec.Template.Spec.ServiceAccountName == sa {
			return common.DiagnosticError("canonical runtime ServiceAccount is shared by another workload")
		}
	}
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: binding + "-runtime", Namespace: dep.Namespace, Labels: map[string]string{OwnerLabel: binding}}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{BindingGVK.Group}, Resources: []string{"mediationbindings"}, ResourceNames: []string{binding}, Verbs: []string{"get"}}}}
	roleBinding := &rbacv1.RoleBinding{ObjectMeta: role.ObjectMeta, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: sa, Namespace: dep.Namespace}}}
	for _, desired := range []client.Object{role, roleBinding} {
		existing := desired.DeepCopyObject().(client.Object)
		err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
		if apierrors.IsNotFound(err) {
			if err := r.Create(ctx, desired); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if existing.GetLabels()[OwnerLabel] != binding {
			return common.DiagnosticError("runtime access resource ownership conflict")
		}
		base := existing.DeepCopyObject().(client.Object)
		switch value := existing.(type) {
		case *rbacv1.Role:
			value.Rules = role.Rules
		case *rbacv1.RoleBinding:
			if value.RoleRef != roleBinding.RoleRef {
				return common.DiagnosticError("runtime RoleBinding target changed")
			}
			value.Subjects = roleBinding.Subjects
		}
		if !reflect.DeepEqual(existing, base) {
			if err := r.Patch(ctx, existing, client.MergeFrom(base)); err != nil {
				return err
			}
		}
	}
	return nil
}
