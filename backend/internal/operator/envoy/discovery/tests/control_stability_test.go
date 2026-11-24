// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package discovery_test

import (
	"context"
	discovery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"reflect"
	"testing"
)

func TestOperationalControlsDoNotRotateUnchangedProfileGenerations(t *testing.T) {
	ctx := context.Background()
	c, cfg, _, ids := optest.TopologyFixture(t)
	for _, name := range []string{"agent", "peer"} {
		dep := &appsv1.Deployment{}
		if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: name}, dep); err != nil {
			t.Fatal(err)
		}
		dep.Spec.Template.Spec.ServiceAccountName = name
		dep.Spec.Template.Spec.Containers[0].ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/ready", Port: intstr.FromInt(8080)}}}
		if name == "agent" {
			dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "A2A_HTTP_URLS", Value: `{"peer":"http://peer:80"}`}, {Name: "NOA_MODERATOR_URL", Value: "http://peer:80"}}
		}
		if err := c.Update(ctx, dep); err != nil {
			t.Fatal(err)
		}
	}
	compiler := &discovery.Discovery{Reader: c, Config: cfg}
	baseline, _, _, err := compiler.BuildTopology(ctx, "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 64; i++ {
		current, _, _, err := compiler.BuildTopology(ctx, "team", ids)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(current, baseline) {
			t.Fatal("unchanged topology rotated immutable profiles; this would restart protected workloads on resync")
		}
	}
}
