// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package qualification_test

import (
	"context"
	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func TestAdditiveEgressPoliciesCannotWidenProtectedBoundary(t *testing.T) {
	for _, tc := range []struct {
		name     string
		types    []networkingv1.PolicyType
		selector metav1.LabelSelector
		owner    string
		deny     bool
	}{
		{"ingress only", []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, metav1.LabelSelector{}, "", false},
		{"explicit wildcard egress", []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, metav1.LabelSelector{}, "", true},
		{"implicit egress", nil, metav1.LabelSelector{}, "", true},
		{"match expression", []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "app", Operator: metav1.LabelSelectorOpIn, Values: []string{"agent"}}}}, "", true},
		{"forged owner label", []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, metav1.LabelSelector{}, "binding", true},
		{"other application", []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, metav1.LabelSelector{MatchLabels: map[string]string{"app": "other"}}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, dep := optest.Fixture(t)
			if err := networkingv1.AddToScheme(c.Scheme()); err != nil {
				t.Fatal(err)
			}
			p := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "additional", Namespace: dep.Namespace, Labels: map[string]string{"ioc.cisco.com/binding": tc.owner}}, Spec: networkingv1.NetworkPolicySpec{PodSelector: tc.selector, PolicyTypes: tc.types, Egress: []networkingv1.NetworkPolicyEgressRule{{}}}}
			if err := c.Create(context.Background(), p); err != nil {
				t.Fatal(err)
			}
			err := (&qualification.Runtime{Reader: c}).CheckSelectors(context.Background(), dep, "binding")
			if (err != nil) != tc.deny {
				t.Fatalf("additional policy qualification error=%v, wanted deny=%v", err, tc.deny)
			}
		})
	}
}
