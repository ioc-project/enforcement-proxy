// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
)

func Release() common.Release {
	digest := "@sha256:" + strings.Repeat("a", 64)
	return common.Release{NodeGuardImage: "registry/guard" + digest, NodeGuardPublicKey: base64.StdEncoding.EncodeToString(ed25519.NewKeyFromSeed(make([]byte, 32)).Public().(ed25519.PublicKey)), ID: "test-release", IstioVersion: "1.29.0", EnvoyVersion: "1.37.0", ProxyImage: "registry/proxy" + digest, GoImage: "registry/go" + digest, WasmImage: "registry/wasm" + digest, WasmSHA256: strings.Repeat("b", 64), ABIQualified: true}
}

func RuntimeValues() map[string]string {
	return map[string]string{"IOC_NODE_GUARD_IMAGE": Release().NodeGuardImage, "IOC_NODE_GUARD_PUBLIC_KEY": Release().NodeGuardPublicKey, "CF_ENFORCEMENT_ADDRESS": "cf:50051", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true", "AUDIT_QUEUE_CAPACITY": "256", "AUDIT_RPC_TIMEOUT": "2s", "MAX_MEDIATED_BODY_BYTES": "65536", "AUDIT_CAPTURE_MAX_BYTES": "1024", "AUDIT_REDACT_PATTERNS": "[]", "BOUNDARY_ACTIVITY_ENABLED": "true", "BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL": "true", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://collector:4318/v1/traces"}
}

func Fixture(t *testing.T) (client.Client, common.Config, *appsv1.Deployment) {
	t.Helper()
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = networkingv1.AddToScheme(s)
	_ = appsv1.AddToScheme(s)
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "team", UID: "deployment-uid"}, Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agent"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "agent"}, Annotations: map[string]string{"foreign": "keep"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "app:test"}}}}}}
	cfg := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "runtime", Namespace: "operator"}, Data: RuntimeValues()}
	c := fake.NewClientBuilder().WithScheme(s).
		WithObjects(dep, cfg).WithStatusSubresource(kube.Object(kube.BindingGVK, "", "")).Build()
	operatorConfig := common.Config{Namespace: "operator", RuntimeConfigMap: "runtime", Release: Release(), AllowInsecureDevelopment: true, TelemetryProvider: "otel"}
	return c, operatorConfig, dep
}
