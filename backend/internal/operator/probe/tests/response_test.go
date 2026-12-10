// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package probe_test

import (
	nativeprobe "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/probe"
	corev1 "k8s.io/api/core/v1"
	"testing"
)

func TestResponseSettingComesFromImmutableProxyEnvironment(t *testing.T) {
	t.Setenv("A2A_RESPONSE_ENABLED", "true")
	for _, tc := range []struct {
		name       string
		containers []corev1.Container
		want       string
		valid      bool
	}{
		{"request only default", []corev1.Container{{Name: "istio-proxy"}}, "", true},
		{"explicit disabled", []corev1.Container{{Name: "istio-proxy", Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "false"}}}}, "false", true},
		{"explicit enabled", []corev1.Container{{Name: "istio-proxy", Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "true"}}}}, "true", true},
		{"application setting ignored", []corev1.Container{{Name: "app", Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "true"}}}, {Name: "istio-proxy"}}, "", true},
		{"missing proxy", []corev1.Container{{Name: "app"}}, "", false},
		{"duplicate proxy", []corev1.Container{{Name: "istio-proxy"}, {Name: "istio-proxy"}}, "", false},
		{"duplicate setting", []corev1.Container{{Name: "istio-proxy", Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "false"}, {Name: "A2A_RESPONSE_ENABLED", Value: "true"}}}}, "", false},
		{"mutable reference", []corev1.Container{{Name: "istio-proxy", Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", ValueFrom: &corev1.EnvVarSource{}}}}}, "", false},
		{"unresolved envFrom", []corev1.Container{{Name: "istio-proxy", EnvFrom: []corev1.EnvFromSource{{}}}}, "", false},
		{"enabled literal requires qualification even with envFrom", []corev1.Container{{Name: "istio-proxy", EnvFrom: []corev1.EnvFromSource{{}}, Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "true"}}}}, "true", true},
		{"unresolved MCP envFrom", []corev1.Container{{Name: "istio-proxy", EnvFrom: []corev1.EnvFromSource{{}}, Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "false"}}}}, "", false},
		{"both literals override envFrom", []corev1.Container{{Name: "istio-proxy", EnvFrom: []corev1.EnvFromSource{{}}, Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "true"}, {Name: "MCP_RESPONSE_ENABLED", Value: "false"}}}}, "true", true},
		{"MCP enables qualification", []corev1.Container{{Name: "istio-proxy", Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "false"}, {Name: "MCP_RESPONSE_ENABLED", Value: "true"}}}}, "true", true},
		{"malformed MCP setting even when A2A enabled", []corev1.Container{{Name: "istio-proxy", Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "true"}, {Name: "MCP_RESPONSE_ENABLED", Value: "invalid"}}}}, "", false},
		{"malformed setting", []corev1.Container{{Name: "istio-proxy", Env: []corev1.EnvVar{{Name: "A2A_RESPONSE_ENABLED", Value: "invalid"}}}}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := nativeprobe.ProxyResponseSetting(corev1.Pod{Spec: corev1.PodSpec{Containers: tc.containers}})
			if (err == nil) != tc.valid || tc.valid && got != tc.want {
				t.Fatalf("setting=%q error=%v; want=%q valid=%v", got, err, tc.want, tc.valid)
			}
		})
	}
}
