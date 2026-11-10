// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	corev1 "k8s.io/api/core/v1"
)

func MCPGuard(image string) corev1.Container {
	disabled, zero := false, int64(0)
	return corev1.Container{Name: "mcp-ingress-guard", Image: image, SecurityContext: &corev1.SecurityContext{RunAsUser: &zero, RunAsNonRoot: &disabled, AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"NET_ADMIN", "BPF"}}, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}, AppArmorProfile: &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeUnconfined}}}
}
