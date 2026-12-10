// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"fmt"
	"strconv"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	corev1 "k8s.io/api/core/v1"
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
	settings := make(map[string]string, 2)
	enabled := false
	for _, variable := range proxy.Env {
		if variable.Name != runtimeconfig.EnvA2AResponseEnabled && variable.Name != runtimeconfig.EnvMCPResponseEnabled {
			continue
		}
		if _, found := settings[variable.Name]; found || variable.ValueFrom != nil {
			return "", fmt.Errorf("%s must be one immutable literal", variable.Name)
		}
		settings[variable.Name] = variable.Value
		if variable.Value == "" {
			continue
		}
		value, err := strconv.ParseBool(variable.Value)
		if err != nil {
			return "", fmt.Errorf("invalid proxy setting %s", variable.Name)
		}
		enabled = enabled || value
	}
	if enabled {
		return "true", nil
	}
	// A known enabled gate already requires the fence. Without one, a
	// missing literal could let an envFrom source enable an unqualified gate.
	if len(proxy.EnvFrom) != 0 && len(settings) != 2 {
		return "", fmt.Errorf("proxy response settings cannot be resolved from envFrom")
	}
	if settings[runtimeconfig.EnvA2AResponseEnabled] != "" || settings[runtimeconfig.EnvMCPResponseEnabled] != "" {
		return "false", nil
	}
	return "", nil
}
