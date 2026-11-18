// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func TopologyFixture(t *testing.T) (client.Client, common.Config, *corev1.ConfigMap, reconciler.IdentityConfig) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = appsv1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	_ = networkingv1.AddToScheme(scheme)
	_ = discoveryv1.AddToScheme(scheme)
	scheme.AddKnownTypeWithName(kube.BindingGVK, &unstructured.Unstructured{})
	objects := []client.Object{}
	ids := reconciler.IdentityConfig{MASID: "canonical-mas", Workloads: []reconciler.WorkloadIdentity{}}
	for _, name := range []string{"agent", "peer", "tool"} {
		id := reconciler.WorkloadIdentity{Reference: kube.DeploymentReference("team", name), Kind: reconciler.AgentResource, AgentID: "canonical-" + name}
		if name == "tool" {
			id.Kind = reconciler.MCPResource
			id.MCPServerID = id.AgentID
			id.AgentID = ""
		}
		ids.Workloads = append(ids.Workloads, id)
		dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", UID: types.UID(name + "-uid")}, Spec: appsv1.DeploymentSpec{Replicas: openShellTestInt32(1), Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "example/app@sha256:" + strings.Repeat("a", 64), Command: []string{"/app"}, ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/app", "ready"}}}}, Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: 8080}}}}}}}}
		if name == "agent" {
			dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "A2A_HTTP_URLS", Value: `{"peer":"http://peer.team.svc:80/a2a","alias":"http://peer:80/a2a"}`}, {Name: "MCP_SERVER_URL", Value: "http://tool:80/mcp"}, {Name: "OPENAI_BASE_URL", Value: "https://api.example/v1"}, {Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: "http/protobuf"}, {Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "http://telemetry:4318"}}
		}
		objects = append(objects, dep, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", UID: types.UID(name + "-svc")}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": name}, Ports: []corev1.ServicePort{{Name: "http", Port: 80, TargetPort: intstr.FromString("http")}}}})
	}
	ids.ExternalDestinations = []reconciler.ExternalIdentity{{Setting: "OPENAI_BASE_URL", AgentID: "canonical-provider"}}
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "identity", Namespace: "operator", UID: "source-uid"}, Data: map[string]string{"namespace": "team", "adapter": "openshell"}}
	// Preserve API-managed metadata so topology tests can distinguish stable
	// desired-generation hashes from the exact native objects kept for recovery.
	return fake.NewClientBuilder().WithScheme(scheme).WithReturnManagedFields().WithObjects(objects...).Build(), common.Config{Installation: "install", WorkloadNamespaces: []string{"team"}}, source, ids
}

func openShellTestInt32(v int32) *int32 { return &v }
