// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

type mcpLoopback struct {
	GuardImage   string `json:"guard_image"`
	ListenerPort int    `json:"listener_port"`
	BackendPort  int    `json:"backend_port"`
}

func (r *Reconciler) mcpLoopbackIntegration(ctx context.Context, dep *appsv1.Deployment) (*mcpLoopback, error) {
	settings, err := r.deploymentSettings(ctx, dep)
	if err != nil {
		return nil, err
	}
	if settings["MCP_SERVER_HOST"] != "127.0.0.1" {
		return nil, nil
	}
	if settings["MCP_SERVER_PORT"] != "8001" || settings["MCP_INGRESS_PORT"] != "8002" {
		return nil, diagnosticError("loopback MCP requires explicit backend 8001 and protected ingress 8002")
	}
	runtime := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		return nil, err
	}
	image := runtime.Data["MCP_GUARD_IMAGE"]
	if !digestImage.MatchString(image) {
		return nil, diagnosticError("loopback MCP requires a release-qualified immutable ingress guard image")
	}
	count := 0
	for _, init := range dep.Spec.Template.Spec.InitContainers {
		if init.Name == "mcp-ingress-guard" {
			if !validMCPGuard(init, image) {
				return nil, diagnosticError("MCP ingress guard differs from the release-qualified loader")
			}
			count++
		}
	}
	if count != 1 {
		return nil, diagnosticError("loopback MCP requires exactly one release-qualified ingress guard init container")
	}
	return &mcpLoopback{GuardImage: image, ListenerPort: 8002, BackendPort: 8001}, nil
}

func validMCPGuard(container corev1.Container, image string) bool {
	disabled, zero := false, int64(0)
	expected := &corev1.SecurityContext{RunAsUser: &zero, RunAsNonRoot: &disabled, AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"NET_ADMIN", "BPF"}}, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}, AppArmorProfile: &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeUnconfined}}
	return container.RestartPolicy == nil && container.Lifecycle == nil && container.StartupProbe == nil && container.LivenessProbe == nil && container.ReadinessProbe == nil && container.Image == image && digestImage.MatchString(image) && len(container.Command) == 0 && len(container.Args) == 0 && len(container.Env) == 0 && len(container.EnvFrom) == 0 && len(container.VolumeMounts) == 0 && len(container.VolumeDevices) == 0 && container.WorkingDir == "" && len(container.Ports) == 0 && reflect.DeepEqual(container.SecurityContext, expected)
}
func validateCanonicalPodProtection(pod corev1.Pod, dep *appsv1.Deployment, image string) error {
	// The one-shot privileged loader is permitted only as an exact immutable
	// installation artifact already validated in this Deployment's input.
	copy := pod.DeepCopy()
	retained := []corev1.Container{}
	count := 0
	for _, init := range copy.Spec.InitContainers {
		if init.Name == "mcp-ingress-guard" {
			if image == "" || !validMCPGuard(init, image) {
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
	return validateLocalPodProtection(*copy)
}

func mcpLoopbackPatch(config mcpLoopback) []interface{} {
	cluster := fmt.Sprintf("inbound|%d||", config.ListenerPort)
	match := map[string]interface{}{"context": "SIDECAR_INBOUND", "cluster": map[string]interface{}{"name": cluster}}
	// Istio's inbound cluster may use ORIGINAL_DST/CLUSTER_PROVIDED. A proto
	// MERGE preserves default enum fields, so ROUND_ROBIN (zero) cannot clear
	// that policy. Remove and add the exact named cluster instead; this also
	// discards incompatible original_dst_lb_config without changing route refs.
	replacement := map[string]interface{}{
		"name": cluster, "type": "STATIC", "lb_policy": "ROUND_ROBIN", "connect_timeout": "10s",
		"load_assignment": map[string]interface{}{"cluster_name": cluster, "endpoints": []interface{}{
			map[string]interface{}{"lb_endpoints": []interface{}{
				map[string]interface{}{"endpoint": map[string]interface{}{"address": map[string]interface{}{
					"socket_address": map[string]interface{}{"address": "127.0.0.1", "port_value": int64(config.BackendPort)},
				}}},
			}},
		}},
	}
	return []interface{}{
		map[string]interface{}{"applyTo": "CLUSTER", "match": match, "patch": map[string]interface{}{"operation": "REMOVE"}},
		map[string]interface{}{"applyTo": "CLUSTER", "match": match, "patch": map[string]interface{}{"operation": "ADD", "value": replacement}},
	}
}
func validMCPLoopbackDump(raw []byte, config mcpLoopback) bool {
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

// FastMCP's loopback host protection still sees its intended local authority;
// the caller keeps the original Service URL and canonical destination identity.
func mcpLoopbackAuthorityPatch(config mcpLoopback) map[string]interface{} {
	return map[string]interface{}{"applyTo": "HTTP_ROUTE", "match": map[string]interface{}{"context": "SIDECAR_INBOUND", "routeConfiguration": map[string]interface{}{"portNumber": int64(config.ListenerPort), "vhost": map[string]interface{}{"route": map[string]interface{}{"action": "ROUTE"}}}}, "patch": map[string]interface{}{"operation": "MERGE", "value": map[string]interface{}{"route": map[string]interface{}{"host_rewrite_literal": fmt.Sprintf("127.0.0.1:%d", config.BackendPort)}}}}
}
