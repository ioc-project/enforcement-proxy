// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification

import (
	"encoding/json"
	"fmt"
	"reflect"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
)

func ValidMCPLoopbackDump(raw []byte, config contract.MCPLoopback) bool {
	var root interface{}
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	found := false
	addressCount := 0
	rewriteCount := 0
	valid := true
	var walk func(interface{})
	walk = func(value interface{}) {
		switch node := value.(type) {
		case map[string]interface{}:
			if node["cluster"] == fmt.Sprintf("inbound|%d||", config.ListenerPort) {
				rewrite, _ := node["host_rewrite_literal"].(string)
				if rewrite == "" {
					rewrite, _ = node["hostRewriteLiteral"].(string)
				}
				if rewrite != fmt.Sprintf("127.0.0.1:%d", config.BackendPort) {
					valid = false
				} else {
					rewriteCount++
				}
			}
			if node["name"] == fmt.Sprintf("inbound|%d||", config.ListenerPort) {
				// Proto JSON may omit default STATIC/ROUND_ROBIN enum values.
				// Explicit alternatives cannot qualify as the protected endpoint.
				for key, expected := range map[string]interface{}{"type": "STATIC", "lb_policy": "ROUND_ROBIN", "lbPolicy": "ROUND_ROBIN"} {
					if actual, exists := node[key]; exists && actual != expected {
						valid = false
					}
				}
				for _, key := range []string{"original_dst_lb_config", "originalDstLbConfig", "load_balancing_policy", "loadBalancingPolicy"} {
					if _, exists := node[key]; exists {
						valid = false
					}
				}
				load, _ := node["load_assignment"].(map[string]interface{})
				if load == nil {
					load, _ = node["loadAssignment"].(map[string]interface{})
				}
				if load != nil {
					found = true
					var endpoints func(interface{})
					endpoints = func(v interface{}) {
						switch item := v.(type) {
						case map[string]interface{}:
							socket, _ := item["socket_address"].(map[string]interface{})
							if socket == nil {
								socket, _ = item["socketAddress"].(map[string]interface{})
							}
							if socket != nil {
								addressCount++
								port, ok := socket["port_value"].(float64)
								if !ok {
									port, _ = socket["portValue"].(float64)
								}
								if socket["address"] != "127.0.0.1" || int(port) != config.BackendPort {
									valid = false
								}
							}
							for _, child := range item {
								endpoints(child)
							}
						case []interface{}:
							for _, child := range item {
								endpoints(child)
							}
						}
					}
					endpoints(load)
				}
			}
			for key, child := range node {
				if key == "warming_state" || key == "warmingState" || key == "draining_state" || key == "drainingState" || key == "dynamic_warming_clusters" || key == "dynamicWarmingClusters" || key == "dynamic_draining_clusters" || key == "dynamicDrainingClusters" {
					continue
				}
				walk(child)
			}
		case []interface{}:
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(root)
	return found && valid && addressCount > 0 && rewriteCount > 0
}

func ValidMCPGuard(container corev1.Container, image string) bool {
	disabled, zero := false, int64(0)
	expected := &corev1.SecurityContext{RunAsUser: &zero, RunAsNonRoot: &disabled, AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"NET_ADMIN", "BPF"}}, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}, AppArmorProfile: &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeUnconfined}}
	return container.RestartPolicy == nil && container.Lifecycle == nil && container.StartupProbe == nil && container.LivenessProbe == nil && container.ReadinessProbe == nil && container.Image == image && common.DigestImage.MatchString(image) && len(container.Command) == 0 && len(container.Args) == 0 && len(container.Env) == 0 && len(container.EnvFrom) == 0 && len(container.VolumeMounts) == 0 && len(container.VolumeDevices) == 0 && container.WorkingDir == "" && len(container.Ports) == 0 && reflect.DeepEqual(container.SecurityContext, expected)
}

func ValidateCanonicalPodProtection(pod corev1.Pod, dep *appsv1.Deployment, image string) error {
	// The one-shot privileged loader is permitted only as an exact immutable
	// installation artifact already validated in this Deployment's input.
	copy := pod.DeepCopy()
	retained := []corev1.Container{}
	count := 0
	for _, init := range copy.Spec.InitContainers {
		if init.Name == "mcp-ingress-guard" {
			if image == "" || !ValidMCPGuard(init, image) {
				return fmt.Errorf("unqualified MCP ingress guard")
			}
			count++
			continue
		}
		retained = append(retained, init)
	}
	if image != "" && count != 1 {
		return fmt.Errorf("missing MCP ingress guard")
	}
	copy.Spec.InitContainers = retained
	return ValidateLocalPodProtection(*copy)
}
