// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package qualification

import (
	"context"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"strings"
)

// compatibleMeshDestination admits only the existing exact, certificate-bound
// internal mesh transport convention. It cannot select external providers or
// change routing, disable TLS, introduce subsets or customize validation.
func (r *Runtime) compatibleMeshDestination(ctx context.Context, object unstructured.Unstructured, namespace string) (bool, error) {
	spec, ok := object.Object["spec"].(map[string]any)
	if !ok || len(spec) != 2 {
		return false, nil
	}
	host, ok := spec["host"].(string)
	suffix := "." + namespace + ".svc.cluster.local"
	if !ok || !strings.HasSuffix(host, suffix) {
		return false, nil
	}
	name := strings.TrimSuffix(host, suffix)
	if name == "" || strings.ContainsAny(name, ".*") {
		return false, nil
	}
	policy, ok := spec["trafficPolicy"].(map[string]any)
	if !ok || len(policy) != 1 {
		return false, nil
	}
	tls, ok := policy["tls"].(map[string]any)
	if !ok || len(tls) != 2 || tls["mode"] != "ISTIO_MUTUAL" {
		return false, nil
	}
	sans, ok := tls["subjectAltNames"].([]any)
	if !ok || len(sans) != 1 {
		return false, nil
	}
	service := &corev1.Service{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, service); err != nil {
		return false, err
	}
	if service.Spec.ExternalName != "" || len(service.Spec.Selector) == 0 {
		return false, nil
	}
	deployments := &appsv1.DeploymentList{}
	if err := r.List(ctx, deployments, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	account := ""
	owners := 0
	for _, dep := range deployments.Items {
		if dep.DeletionTimestamp != nil || !labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
			continue
		}
		owners++
		account = dep.Spec.Template.Spec.ServiceAccountName
	}
	if owners != 1 {
		return false, nil
	}
	if account == "" {
		account = "default"
	}
	return sans[0] == "spiffe://cluster.local/ns/"+namespace+"/sa/"+account, nil
}
