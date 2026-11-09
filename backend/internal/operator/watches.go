// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"reflect"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

func (r *Reconciler) requestsForObject(ctx context.Context, object client.Object) []ctrl.Request {
	return r.canonicalRequestsForObject(ctx, object)
}

func bindingWatchPredicate() predicate.Predicate {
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
