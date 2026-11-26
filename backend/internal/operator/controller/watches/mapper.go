// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package watches

import (
	"context"
	"reflect"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
)

const IdentityConfigLabel = "ioc.cisco.com/identity-config"

const RequestPrefix = "identity:"

type Mapper struct {
	client.Reader
	Config common.Config
}

func (r *Mapper) Requests(ctx context.Context, object client.Object) []ctrl.Request {
	configs := &corev1.ConfigMapList{}
	if err := r.List(ctx, configs, client.InNamespace(r.Config.Namespace), client.MatchingLabels{IdentityConfigLabel: "true"}); err != nil {
		return nil
	}
	var requests []ctrl.Request
	seen := map[string]bool{}
	enqueue := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			requests = append(requests, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: RequestPrefix + name}})
		}
	}
	for _, config := range configs.Items {
		if !kube.OwnedByInstallation(&config, r.Config) {
			continue
		}
		if object.GetNamespace() == r.Config.Namespace || config.Data["namespace"] == object.GetNamespace() {
			enqueue(config.Name)
		}
	}
	// A deleted identity ConfigMap cannot route the subsequent Deployment/Pod
	// deletion events. Retained bindings must keep their retirement queue alive.
	if kube.Contains(r.Config.WorkloadNamespaces, object.GetNamespace()) {
		bindings := &unstructured.UnstructuredList{}
		bindings.SetGroupVersionKind(kube.BindingGVK.GroupVersion().WithKind("MediationBindingList"))
		if err := r.List(ctx, bindings, client.InNamespace(object.GetNamespace())); err != nil {
			return requests
		}
		for _, binding := range bindings.Items {
			if kube.OwnedByInstallation(&binding, r.Config) {
				enqueue(binding.GetAnnotations()[kube.SourceAnnotation])
			}
		}
	}
	return requests
}

func BindingPredicate() predicate.Predicate {
	return predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		oldBinding, oldOK := e.ObjectOld.(*unstructured.Unstructured)
		newBinding, newOK := e.ObjectNew.(*unstructured.Unstructured)
		if !oldOK || !newOK || oldBinding == nil || newBinding == nil {
			return false
		}
		// Lease renewals update status on every active reconciliation. Enqueuing
		// those writes would create an unbounded renewal loop. Keep all durable
		// changes, including deletionTimestamp, finalizers and source routing.
		oldBinding, newBinding = oldBinding.DeepCopy(), newBinding.DeepCopy()
		for _, binding := range []*unstructured.Unstructured{oldBinding, newBinding} {
			delete(binding.Object, "status")
			binding.SetResourceVersion("")
			binding.SetManagedFields(nil)
		}
		return !reflect.DeepEqual(oldBinding.Object, newBinding.Object)
	}}
}
