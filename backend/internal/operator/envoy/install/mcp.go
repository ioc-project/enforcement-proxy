// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package install

import (
	"fmt"

	contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
)

func MCPLoopbackPatch(config contract.MCPLoopback) []interface{} {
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

// FastMCP's loopback host protection still sees its intended local authority;
// the caller keeps the original Service URL and canonical destination identity.
func mcpLoopbackAuthorityPatch(config contract.MCPLoopback) map[string]interface{} {
	return map[string]interface{}{"applyTo": "HTTP_ROUTE", "match": map[string]interface{}{"context": "SIDECAR_INBOUND", "routeConfiguration": map[string]interface{}{"portNumber": int64(config.ListenerPort), "vhost": map[string]interface{}{"route": map[string]interface{}{"action": "ROUTE"}}}}, "patch": map[string]interface{}{"operation": "MERGE", "value": map[string]interface{}{"route": map[string]interface{}{"host_rewrite_literal": fmt.Sprintf("127.0.0.1:%d", config.BackendPort)}}}}
}
