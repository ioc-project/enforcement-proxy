// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
)

func QualifiedProxySecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{RunAsUser: ptr.To(int64(1337)), RunAsGroup: ptr.To(int64(1337))}
}

func QualifiedApplicationSecurityContext() *corev1.PodSecurityContext {
	return &corev1.PodSecurityContext{RunAsUser: ptr.To(int64(65532)), RunAsGroup: ptr.To(int64(65532))}
}
