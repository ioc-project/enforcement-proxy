// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"testing"
	"time"
)

func TestSHADiConditionsRecoverWithFreshGrantAndResetOnRevocation(t *testing.T) {
	r, _, _, _ := fixture(t)
	ctx := context.Background()
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "shadi-identities", Namespace: r.Config.Namespace, UID: "source-uid"}}
	if err := r.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	binding := Object(BindingGVK, "team", "shadi-binding")
	binding.SetUID("binding-uid")
	binding.Object["spec"] = map[string]interface{}{"configurationHash": "generation"}
	if err := r.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := r.status(ctx, binding, map[string]bool{"Qualified": false, "ProxyReady": false, "ProfileResolved": false, "DeploymentPatched": false, "JournalReachable": false}, "SHADiPhysicalCredentialInstallationFailed"); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []struct {
		phase     string
		revoked   bool
		qualified bool
	}{{"Prepared", true, false}, {"Active", false, true}, {"Prepared", true, false}} {
		current := &corev1.ConfigMap{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(source), current); err != nil {
			t.Fatal(err)
		}
		r.canonical = &canonicalContext{source: current.DeepCopy(), observedAt: time.Now()}
		pods := map[string][]string(nil)
		if !stage.revoked {
			pods = map[string][]string{"pod-uid": {"10.0.0.1"}}
		}
		if err := r.writeCanonicalSHADiGrant(ctx, current, binding, pods, stage.revoked, stage.phase); err != nil {
			t.Fatal(err)
		}
		actual := Object(BindingGVK, "team", "shadi-binding")
		if err := r.Get(ctx, client.ObjectKeyFromObject(binding), actual); err != nil {
			t.Fatal(err)
		}
		want := "False"
		if stage.qualified {
			want = "True"
		}
		if condition(actual, "Qualified") != want || condition(actual, "ProxyReady") != want {
			t.Fatalf("%s qualification conditions stale: %v", stage.phase, actual.Object["status"])
		}
		if condition(actual, "ProfileResolved") != "True" || condition(actual, "DeploymentPatched") != "True" {
			t.Fatalf("prepared physical configuration kept stale failure: %v", actual.Object["status"])
		}
		if condition(actual, "JournalReachable") == "True" {
			t.Fatal("unprobed journal reported reachable")
		}
		revoked, _, _ := unstructured.NestedBool(actual.Object, "status", "runtimeGate", "revoked")
		if revoked != stage.revoked {
			t.Fatal("condition sync changed admission safety")
		}
	}
}
