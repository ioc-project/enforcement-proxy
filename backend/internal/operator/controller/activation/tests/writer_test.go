// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activation_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/activation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestGrantCannotRefreshOldQualificationEvidence(t *testing.T) {
	for _, age := range []time.Duration{5 * time.Second, runtimegate.DefaultMaxLease + time.Second} {
		t.Run(age.String(), func(t *testing.T) {
			ctx := context.Background()
			c, cfg, _ := optest.Fixture(t)
			source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "operator", UID: "source-uid"}}
			if err := c.Create(ctx, source); err != nil {
				t.Fatal(err)
			}
			b := kube.Object(kube.BindingGVK, "team", "binding")
			b.SetUID("binding-uid")
			b.Object["spec"] = map[string]interface{}{"configurationHash": "generation"}
			if err := c.Create(ctx, b); err != nil {
				t.Fatal(err)
			}
			b.Object["status"] = map[string]interface{}{"runtimeGate": map[string]interface{}{"revoked": true}}
			if err := c.Status().Update(ctx, b); err != nil {
				t.Fatal(err)
			}
			observedAt := time.Now().Add(-age)
			writer := &activation.Writer{Client: c, Config: cfg, Observation: &activation.Observation{Source: source, ObservedAt: observedAt}}
			err := writer.Write(ctx, b, map[string][]string{"middleware-pod": {"sandbox"}}, false, "Active")
			expired := age >= runtimegate.DefaultMaxLease
			if (err != nil) != expired {
				t.Fatalf("expired=%v, write error=%v", expired, err)
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
				t.Fatal(err)
			}
			raw, _, _ := unstructured.NestedMap(b.Object, "status", "runtimeGate")
			encoded, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			var grant runtimegate.KubernetesGrant
			if err := json.Unmarshal(encoded, &grant); err != nil {
				t.Fatal(err)
			}
			if grant.Revoked != expired {
				t.Fatalf("unexpected admission state: %+v", grant)
			}
			if !expired && (grant.ExpiresAt.After(observedAt.Add(runtimegate.DefaultMaxLease)) || len(grant.Pods) != 1) {
				t.Fatalf("publication extended the physical evidence lease: %+v", grant)
			}
		})
	}
}
