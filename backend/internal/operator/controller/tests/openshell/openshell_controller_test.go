// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
)

func TestCanonicalOpenShellReportsNativePrerequisitesWithoutMutatingWorkload(t *testing.T) {
	r, c, dep, _ := fixture.Fixture(t)
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "openshell-source", Namespace: r.Config.Namespace, UID: "source-uid", Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "openshell", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-agent\n"}}
	if err := c.Create(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(source), source); err != nil {
		t.Fatal(err)
	}
	if source.Annotations["ioc.cisco.com/reason"] != "OpenShellRuntimePrerequisitesUnavailable" {
		t.Fatalf("wrong native diagnosis: %v", source.Annotations)
	}
	got := dep.DeepCopy()
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Replicas != nil && *got.Spec.Replicas == 0 {
		t.Fatal("unqualified OpenShell stopped source workload")
	}
}
