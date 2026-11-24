// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package discovery_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestPublicCallerIngressIsExplicitAndExact(t *testing.T) {
	ctx := context.Background()
	c, cfg, _, ids := optest.TopologyFixture(t)
	caller := &appsv1.Deployment{}
	key := types.NamespacedName{Namespace: "team", Name: "agent"}
	if err := c.Get(ctx, key, caller); err != nil {
		t.Fatal(err)
	}
	caller.Spec.Template.Spec.ServiceAccountName = "agent"
	caller.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "A2A_HTTP_URLS", Value: `{"peer":"http://peer:80/a2a"}`}, {Name: "NOA_MODERATOR_URL", Value: "http://peer:80"}}
	if err := c.Update(ctx, caller); err != nil {
		t.Fatal(err)
	}
	compiler := &discovery.Discovery{Reader: c, Config: cfg}
	baseline, _, _, err := compiler.BuildTopology(ctx, "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw string) envoy.RouteTable {
		t.Helper()
		var spec envoy.SidecarSpec
		if err := json.Unmarshal([]byte(raw), &spec); err != nil {
			t.Fatal(err)
		}
		in := spec.Mediation.Inbound
		return envoy.RouteTable{Direction: "inbound", Routes: in.Routes, UnmatchedAction: in.UnmatchedAction, ControlRoutes: in.ControlRoutes}
	}
	before := decode(baseline["agent"])
	if before.UnmatchedAction != "deny" || before.MatchControl("POST", "/ask", "inbound|8080||") {
		t.Fatal("undeclared public ingress granted")
	}
	caller.Spec.Template.Annotations = map[string]string{discovery.PublicIngressAnnotation: `[{"method":"POST","path":"/ask","port":8080}]`}
	if err := c.Update(ctx, caller); err != nil {
		t.Fatal(err)
	}
	profiles, _, _, err := compiler.BuildTopology(ctx, "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	after := decode(profiles["agent"])
	if after.UnmatchedAction != "deny" || !after.MatchControl("POST", "/ask", "inbound|8080||") {
		t.Fatal("declared public caller ingress is blocked")
	}
	for _, request := range [][3]string{{"GET", "/ask", "inbound|8080||"}, {"POST", "/ask?extra=1", "inbound|8080||"}, {"POST", "/other", "inbound|8080||"}, {"POST", "/ask", "inbound|15000||"}, {"POST", "/ask", "outbound|8080||peer"}} {
		if after.MatchControl(request[0], request[1], request[2]) {
			t.Fatalf("excess ingress grant: %v", request)
		}
	}
	receiver := decode(profiles["peer"])
	if receiver.MatchControl("POST", "/ask", "inbound|8080||") {
		t.Fatal("moderator lost its certificate-bound source requirement")
	}
	if profiles["agent"] == baseline["agent"] {
		t.Fatal("public ingress did not change profile generation")
	}
}

func TestPublicIngressRejectsUnsafeDeclarations(t *testing.T) {
	for name, raw := range map[string]string{
		"empty": "[]", "null": "null", "trailing": `[{"method":"POST","path":"/ask","port":8080}] {}`,
		"unknown cluster": `[{"method":"POST","path":"/ask","port":8080,"upstream_cluster":"outbound|80||evil"}]`,
		"undeclared port": `[{"method":"POST","path":"/ask","port":9090}]`,
		"proxy admin":     `[{"method":"POST","path":"/ask","port":15000}]`,
		"wildcard":        `[{"method":"*","path":"/ask","port":8080}]`,
		"path wildcard":   `[{"method":"POST","path":"/*","port":8080}]`,
		"duplicate":       `[{"method":"POST","path":"/ask","port":8080},{"method":"POST","path":"/ask","port":8080}]`,
		"business shadow": `[{"method":"POST","path":"/a2a/message:send","port":8080}]`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			c, cfg, _, ids := optest.TopologyFixture(t)
			source := &appsv1.Deployment{}
			if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "agent"}, source); err != nil {
				t.Fatal(err)
			}
			source.Spec.Template.Spec.ServiceAccountName = "agent"
			source.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "A2A_HTTP_URLS", Value: `{"peer":"http://peer:80/a2a"}`}}
			if err := c.Update(ctx, source); err != nil {
				t.Fatal(err)
			}
			compiler := &discovery.Discovery{Reader: c, Config: cfg}
			if _, _, _, err := compiler.BuildTopology(ctx, "team", ids); err != nil {
				t.Fatalf("invalid test baseline: %v", err)
			}
			dep := &appsv1.Deployment{}
			if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "peer"}, dep); err != nil {
				t.Fatal(err)
			}
			dep.Spec.Template.Annotations = map[string]string{discovery.PublicIngressAnnotation: raw}
			// Ensure even an explicitly declared reserved proxy port cannot qualify.
			dep.Spec.Template.Spec.Containers[0].Ports = append(dep.Spec.Template.Spec.Containers[0].Ports, corev1.ContainerPort{ContainerPort: 15000})
			if err := c.Update(ctx, dep); err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := compiler.BuildTopology(ctx, "team", ids); err == nil {
				t.Fatal("unsafe public ingress accepted")
			}
		})
	}
}
