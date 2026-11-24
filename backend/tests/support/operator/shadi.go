// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func SHADiFixture(t *testing.T) (*shadiruntime.Runtime, reconciler.IdentityConfig, reconciler.HTTPPlan, reconciler.SHADiOptions, map[string]*appsv1.Deployment, map[string]string) {
	t.Helper()
	c, cfg, app := Fixture(t)
	r := &shadiruntime.Runtime{Client: c, Config: cfg}
	ctx := context.Background()
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = networkingv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	uid, yes, no := int64(10001), true, false
	app.Spec.Template.Spec.SecurityContext = &corev1.PodSecurityContext{RunAsUser: &uid, RunAsGroup: &uid, RunAsNonRoot: &yes}
	app.Spec.Template.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{RunAsNonRoot: &yes, AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	app.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "MCP_SERVER_URL", Value: "http://tool-service:8001/mcp"}, {Name: "SHADI_MCP_HOST_SERVICE", Value: "planner-mcp"}, {Name: "SHADI_MCP_TOOLS", Value: `["calculate"]`}}
	if err := c.Update(ctx, app); err != nil {
		t.Fatal(err)
	}
	tool := app.DeepCopy()
	tool.Name = "tools"
	tool.UID = "tools-uid"
	tool.ResourceVersion = ""
	tool.Spec.Selector.MatchLabels = map[string]string{"app": "tools"}
	tool.Spec.Template.Labels = map[string]string{"app": "tools"}
	tool.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "SHADI_MCP_HOST_SERVICE", Value: "tools-host"}, {Name: "MCP_SERVER_HOST", Value: "127.0.0.1"}}
	if err := c.Create(ctx, tool); err != nil {
		t.Fatal(err)
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "tool-service", Namespace: "team"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "tools"}, Ports: []corev1.ServicePort{{Port: 8001, TargetPort: intstr.FromInt(8001)}}}}
	if err := c.Create(ctx, service); err != nil {
		t.Fatal(err)
	}
	ids := reconciler.IdentityConfig{Workspace: "default", MASID: "canonical-mas", Workloads: []reconciler.WorkloadIdentity{{Reference: "kubernetes:team/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "canonical-agent"}, {Reference: "kubernetes:team/Deployment:tools", Kind: reconciler.MCPResource, MCPServerID: "canonical-tools"}}}
	model, deps, members, err := r.Model(ctx, "team", ids, "binding")
	if err != nil {
		t.Fatal(err)
	}
	opts := reconciler.SHADiOptions{Installation: "installation", Epoch: "installation:binding-uid:1", OutputDirectory: "/var/run/generated", VerifierService: "binding-verifier", VerifierHost: "binding-verifier", ListenerPort: 8443, WorkloadServices: map[string]string{}, QualifiedIPC: true}
	for name, member := range members {
		opts.WorkloadServices[member.Reference] = name
	}
	plan, err := reconciler.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	images := map[string]string{}
	for _, key := range []string{"SHADI_HOST_IMAGE", "SHADI_MCP_HOST_IMAGE", "SHADI_VERIFIER_IMAGE"} {
		images[key] = "registry/qualified@sha256:" + strings.Repeat("a", 64)
	}
	images["IOC_NODE_GUARD_IMAGE"] = cfg.Release.NodeGuardImage
	images["IOC_NODE_GUARD_PUBLIC_KEY"] = cfg.Release.NodeGuardPublicKey
	return r, ids, plan, opts, deps, images
}
