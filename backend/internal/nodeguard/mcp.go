// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard

import (
	"reflect"
	"regexp"

	corev1 "k8s.io/api/core/v1"
)

const MCPGuardInitName = "mcp-ingress-guard"

var mcpGuardDigest = regexp.MustCompile(`^[^\s@]+@sha256:[a-f0-9]{64}$`)

// ValidMCPGuard preserves the exact one-shot loader contract shared by the
// operator and node CNI. The caller must separately authorize the image and
// require an init container; a digest alone does not grant kernel privileges.
func ValidMCPGuard(container corev1.Container, image string) bool {
	disabled, zero := false, int64(0)
	expected := &corev1.SecurityContext{RunAsUser: &zero, RunAsNonRoot: &disabled, AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"NET_ADMIN", "BPF"}}, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}, AppArmorProfile: &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeUnconfined}}
	return container.RestartPolicy == nil && container.Lifecycle == nil && container.StartupProbe == nil && container.LivenessProbe == nil && container.ReadinessProbe == nil && container.Image == image && mcpGuardDigest.MatchString(image) && len(container.Command) == 0 && len(container.Args) == 0 && len(container.Env) == 0 && len(container.EnvFrom) == 0 && len(container.VolumeMounts) == 0 && len(container.VolumeDevices) == 0 && container.WorkingDir == "" && len(container.Ports) == 0 && reflect.DeepEqual(container.SecurityContext, expected)
}
