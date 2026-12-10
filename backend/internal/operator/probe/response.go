// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"fmt"
	corev1 "k8s.io/api/core/v1"
	"strconv"
)

// ProxyResponseSetting reads the actual admitted proxy's immutable runtime
// setting. The operator's own environment cannot determine another Pod's gate.
func ProxyResponseSetting(pod corev1.Pod) (string, error) {
	var proxy *corev1.Container
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name != "istio-proxy" {
			continue
		}
		if proxy != nil {
			return "", fmt.Errorf("duplicate injected proxy")
		}
		proxy = &pod.Spec.Containers[i]
	}
	if proxy == nil {
		return "", fmt.Errorf("missing injected proxy")
	}
	setting, found := "", false
	for _, variable := range proxy.Env {
		if variable.Name != "A2A_RESPONSE_ENABLED" {
			continue
		}
		if found || variable.ValueFrom != nil {
			return "", fmt.Errorf("response setting must be one immutable literal")
		}
		found, setting = true, variable.Value
	}
	if !found && len(proxy.EnvFrom) != 0 {
		return "", fmt.Errorf("response setting cannot be resolved from envFrom")
	}
	if setting != "" {
		if _, err := strconv.ParseBool(setting); err != nil {
			return "", fmt.Errorf("invalid proxy response setting")
		}
	}
	return setting, nil
}
