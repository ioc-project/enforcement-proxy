// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package qualification_test

import (
	"context"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"testing"
)

func TestOnlyExactCertificateBoundInternalMeshRulesAvoidProviderConflicts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*unstructured.Unstructured, *corev1.Service, *appsv1.Deployment)
		allowed bool
	}{
		{"ambiguous service owner", func(*unstructured.Unstructured, *corev1.Service, *appsv1.Deployment) {}, false},
		{"exact internal mesh", func(*unstructured.Unstructured, *corev1.Service, *appsv1.Deployment) {}, true},
		{"external provider", func(o *unstructured.Unstructured, _ *corev1.Service, _ *appsv1.Deployment) {
			_ = unstructured.SetNestedField(o.Object, "model.example", "spec", "host")
		}, false},
		{"wildcard mesh", func(o *unstructured.Unstructured, _ *corev1.Service, _ *appsv1.Deployment) {
			_ = unstructured.SetNestedField(o.Object, "*.team.svc.cluster.local", "spec", "host")
		}, false},
		{"plaintext", func(o *unstructured.Unstructured, _ *corev1.Service, _ *appsv1.Deployment) {
			_ = unstructured.SetNestedField(o.Object, "DISABLE", "spec", "trafficPolicy", "tls", "mode")
		}, false},
		{"wrong SAN", func(o *unstructured.Unstructured, _ *corev1.Service, _ *appsv1.Deployment) {
			_ = unstructured.SetNestedSlice(o.Object, []any{"spiffe://cluster.local/ns/team/sa/other"}, "spec", "trafficPolicy", "tls", "subjectAltNames")
		}, false},
		{"extra validator", func(o *unstructured.Unstructured, _ *corev1.Service, _ *appsv1.Deployment) {
			_ = unstructured.SetNestedField(o.Object, true, "spec", "trafficPolicy", "tls", "insecureSkipVerify")
		}, false},
		{"additional policy", func(o *unstructured.Unstructured, _ *corev1.Service, _ *appsv1.Deployment) {
			_ = unstructured.SetNestedMap(o.Object, map[string]any{}, "spec", "trafficPolicy", "connectionPool")
		}, false},
		{"external name", func(_ *unstructured.Unstructured, s *corev1.Service, _ *appsv1.Deployment) {
			s.Spec.ExternalName = "model.example"
		}, false},
		{"unselected service", func(_ *unstructured.Unstructured, s *corev1.Service, _ *appsv1.Deployment) { s.Spec.Selector = nil }, false},
		{"moved account", func(_ *unstructured.Unstructured, _ *corev1.Service, d *appsv1.Deployment) {
			d.Spec.Template.Spec.ServiceAccountName = "replaced"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c, _, dep := optest.Fixture(t)
			service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "agent"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "agent"}}}
			rule := &unstructured.Unstructured{Object: map[string]any{"apiVersion": install.ProviderRuleGVK.GroupVersion().String(), "kind": "DestinationRule", "metadata": map[string]any{"namespace": "team", "name": "mesh"}, "spec": map[string]any{"host": "agent.team.svc.cluster.local", "trafficPolicy": map[string]any{"tls": map[string]any{"mode": "ISTIO_MUTUAL", "subjectAltNames": []any{"spiffe://cluster.local/ns/team/sa/default"}}}}}}
			tc.mutate(rule, service, dep)
			if err := c.Update(ctx, dep); err != nil {
				t.Fatal(err)
			}
			if tc.name == "ambiguous service owner" {
				other := dep.DeepCopy()
				other.Name = "other-owner"
				other.ResourceVersion = ""
				other.UID = "other-owner"
				if err := c.Create(ctx, other); err != nil {
					t.Fatal(err)
				}
			}
			for _, obj := range []client.Object{service, rule} {
				if err := c.Create(ctx, obj); err != nil {
					t.Fatal(err)
				}
			}
			err := (&qualification.Runtime{Reader: c}).CheckSelectors(ctx, dep, "binding")
			if (err == nil) != tc.allowed {
				t.Fatalf("selector qualification got %v, allowed=%v", err, tc.allowed)
			}
		})
	}
}
