// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package discovery_test

import (
	"context"
	"encoding/json"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"testing"
)

func TestInspectedProviderAndOperationalCallerRemainDistinct(t *testing.T) {
	ctx := context.Background()
	c, cfg, _, ids := optest.TopologyFixture(t)
	dep := &appsv1.Deployment{}
	key := types.NamespacedName{Namespace: "team", Name: "agent"}
	if err := c.Get(ctx, key, dep); err != nil {
		t.Fatal(err)
	}
	for i, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "A2A_HTTP_URLS" {
			dep.Spec.Template.Spec.Containers[0].Env[i].Value = `{"peer":"http://peer/a2a"}`
		}
	}
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	opaque := &discovery.Discovery{Reader: c, Config: cfg}
	_, _, baselineUnsupported, baselineErr := opaque.BuildTopology(ctx, "team", ids)
	if baselineErr != nil || len(baselineUnsupported["agent"]) != 1 || baselineUnsupported["agent"][0] != "OpaqueHTTPSProvider:OPENAI_BASE_URL" {
		t.Fatalf("opaque HTTPS was accepted: %v %v", baselineUnsupported, baselineErr)
	}
	dep.Spec.Template.Annotations = map[string]string{contract.ProviderTLSAnnotation: `{"OPENAI_BASE_URL":"https://api.example/v1"}`}
	for i, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "A2A_HTTP_URLS" {
			dep.Spec.Template.Spec.Containers[0].Env[i].Value = `{"peer":"http://peer/a2a"}`
		}
		if e.Name == "OPENAI_BASE_URL" {
			dep.Spec.Template.Spec.Containers[0].Env[i].Value = "http://api.example/v1"
		}
	}
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	d := &discovery.Discovery{Reader: c, Config: cfg}
	profiles, _, unsupported, err := d.BuildTopology(ctx, "team", ids)
	if err != nil || len(unsupported["agent"]) != 0 {
		t.Fatalf("inspected provider unsupported: %v %v", unsupported, err)
	}
	var spec envoy.SidecarSpec
	_ = json.Unmarshal([]byte(profiles["agent"]), &spec)
	found := false
	for _, r := range spec.Mediation.Outbound.Routes {
		if r.Protocol == "llm" && r.UpstreamCluster == "outbound|80||api.example" {
			found = true
		}
	}
	if !found {
		t.Fatal("provider was not routed through inspected HTTP")
	}
	peer := &appsv1.Deployment{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "peer"}, peer); err != nil {
		t.Fatal(err)
	}
	peer.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "MCP_SERVER_URL", Value: "http://tool/mcp"}}
	if err := c.Update(ctx, peer); err != nil {
		t.Fatal(err)
	}
	dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "NOA_MODERATOR_URL", Value: "http://peer"}}
	dep.Spec.Template.Annotations = map[string]string{discovery.PublicIngressAnnotation: `[{"method":"POST","path":"/ask","port":8080}]`}
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	profiles, _, unsupported, err = d.BuildTopology(ctx, "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(profiles["agent"]), &spec)
	if !discovery.OperationalOnly(spec) || len(unsupported["agent"]) != 0 || len(spec.Mediation.Outbound.Routes) != 0 {
		t.Fatal("explicit caller not qualified as zero-business operational integration")
	}
	dep.Spec.Template.Annotations = nil
	dep.Spec.Template.Spec.Containers[0].Env = nil
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	_, _, unsupported, err = d.BuildTopology(ctx, "team", ids)
	if err == nil && len(unsupported["agent"]) == 0 {
		t.Fatal("arbitrary route-free member gained coverage")
	}
}
