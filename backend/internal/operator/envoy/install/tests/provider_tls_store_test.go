// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package install_test

import (
	"context"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"testing"
)

func TestExistingProfileUpdatesAndRemovesProviderTLSContract(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	existing := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "binding-profile", Labels: map[string]string{"ioc.cisco.com/binding": "binding"}}, Data: map[string]string{"sidecar-spec.yaml": "old", "administrator-note": "keep"}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	store := &install.Store{Client: c}
	desired := existing.DeepCopy()
	desired.ResourceVersion = ""
	desired.Data = map[string]string{"sidecar-spec.yaml": "inspected", "provider-tls.json": `[{"host":"model.example","port":443}]`}
	for _, contract := range []string{desired.Data["provider-tls.json"], `[{"host":"model.example","port":8443}]`, ""} {
		if contract == "" {
			delete(desired.Data, "provider-tls.json")
		} else {
			desired.Data["provider-tls.json"] = contract
		}
		if err := store.Upsert(ctx, desired, "binding"); err != nil {
			t.Fatal(err)
		}
		got := &corev1.ConfigMap{}
		if err := c.Get(ctx, client.ObjectKeyFromObject(existing), got); err != nil {
			t.Fatal(err)
		}
		actual, present := got.Data["provider-tls.json"]
		if actual != contract || present != (contract != "") {
			t.Fatalf("provider contract not reconciled: actual=%q present=%v expected=%q", actual, present, contract)
		}
		if got.Data["administrator-note"] != "keep" || got.Data["sidecar-spec.yaml"] != "inspected" {
			t.Fatal("profile update lost unrelated data or spec")
		}
	}
}
