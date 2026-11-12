// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package discovery_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	envoydiscovery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestMCPLoopbackKeepsPublicAddressAndGeneratesProtectedCluster(t *testing.T) {
	c, cfg, source := optest.Fixture(t)
	r := &envoydiscovery.Discovery{Reader: c, Config: cfg}
	source.Spec.Template.Spec.ServiceAccountName = "source"
	source.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "MCP_SERVER_URL", Value: "http://tools:8001/mcp"}}
	if err := c.Update(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	image := "guard@sha256:" + strings.Repeat("a", 64)
	runtime := &corev1.ConfigMap{}
	_ = c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "runtime"}, runtime)
	runtime.Data["MCP_GUARD_IMAGE"] = image
	_ = c.Update(context.Background(), runtime)
	target := source.DeepCopy()
	target.Name = "tools"
	target.UID = "tools-uid"
	target.ResourceVersion = ""
	target.Spec.Selector.MatchLabels = map[string]string{"app": "tools"}
	target.Spec.Template.Labels = map[string]string{"app": "tools"}
	target.Spec.Template.Spec.ServiceAccountName = "tools"
	target.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "MCP_SERVER_HOST", Value: "127.0.0.1"}, {Name: "MCP_SERVER_PORT", Value: "8001"}, {Name: "MCP_INGRESS_PORT", Value: "8002"}}
	target.Spec.Template.Spec.InitContainers = []corev1.Container{optest.MCPGuard(image)}
	if err := c.Create(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "tools", Namespace: "team"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "tools"}, Ports: []corev1.ServicePort{{Port: 8001, TargetPort: intstr.FromInt(8002)}}}}
	if err := c.Create(context.Background(), service); err != nil {
		t.Fatal(err)
	}
	// The fixture scheme needs native inventory types, never a running API server.
	addCanonicalSchemes(c)
	ids := reconciler.IdentityConfig{MASID: "canonical", Workloads: []reconciler.WorkloadIdentity{{Reference: "kubernetes:team/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "source-id"}, {Reference: "kubernetes:team/Deployment:tools", Kind: reconciler.MCPResource, MCPServerID: "tools-id"}}}
	profiles, _, _, err := r.BuildTopology(context.Background(), "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(profiles["agent"], "outbound|8001||tools.team.svc.cluster.local") || !strings.Contains(profiles["tools"], "inbound|8002||") {
		t.Fatal("transparent Service/native cluster association changed")
	}
	raw, _ := json.Marshal(envoyadapter.MCPLoopbackPatch(envoyadapter.MCPLoopback{ListenerPort: 8002, BackendPort: 8001}))
	if !strings.Contains(string(raw), "127.0.0.1") || !strings.Contains(string(raw), "8001") {
		t.Fatal("missing explicit loopback backend")
	}
	service.Spec.Ports[0].TargetPort = intstr.FromInt(8001)
	_ = c.Update(context.Background(), service)
	if _, _, _, err := r.BuildTopology(context.Background(), "team", ids); err == nil {
		t.Fatal("direct externally reachable backend accepted")
	}
}

func addCanonicalSchemes(c client.Client) {
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
}
