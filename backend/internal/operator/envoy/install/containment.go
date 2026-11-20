// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package install

import "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

// OpaqueTCPDenyPatch retains HTTP connection managers, whose immutable route
// policy performs admission, but removes every TCP forwarding fallback in the selected direction.
// REPLACE deliberately drops weighted/tunnelling/on-demand forwarding options.
// TCP DNS fallback is unsupported: this profile uses selected UDP cluster DNS.
func OpaqueTCPDenyPatch(context ...string) map[string]interface{} {
	direction := "SIDECAR_OUTBOUND"
	if len(context) > 0 {
		direction = context[0]
	}
	return map[string]interface{}{
		"applyTo": "NETWORK_FILTER",
		"match":   map[string]interface{}{"context": direction, "listener": map[string]interface{}{"filterChain": map[string]interface{}{"filter": map[string]interface{}{"name": "envoy.filters.network.tcp_proxy"}}}},
		"patch":   map[string]interface{}{"operation": "REPLACE", "value": map[string]interface{}{"name": "envoy.filters.network.tcp_proxy", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy", "stat_prefix": "ioc_opaque_denied", "cluster": "BlackHoleCluster"}}},
	}
}

// EgressFence restricts UDP/QUIC to cluster DNS where NetworkPolicy applies.
// Same-Pod/local-node traffic and asynchronous policy installation require
// separate platform controls; observing this object is not a startup barrier.
// TCP admission is provided by
// the separately qualified immutable Istio CNI redirect, HTTP filter and opaque
// TCP deny patch. This is NOT a standalone TCP destination allow-list. Proxy UID
// traffic (xDS, CFN, Kubernetes, upstream transport) remains trusted. A functioning
// NetworkPolicy CNI is required; node-local/external DNS is unsupported here.
func EgressFence(namespace, binding string) *unstructured.Unstructured {
	policy := object(ResourceGVKs[4], namespace, binding+"-egress")
	policy.Object["spec"] = map[string]interface{}{
		"podSelector": map[string]interface{}{"matchLabels": map[string]interface{}{ownerLabel: binding}},
		"policyTypes": []interface{}{"Egress"},
		"egress": []interface{}{
			map[string]interface{}{"ports": []interface{}{map[string]interface{}{"protocol": "TCP"}}},
			map[string]interface{}{
				"to": []interface{}{map[string]interface{}{
					"namespaceSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"kubernetes.io/metadata.name": "kube-system"}},
					"podSelector":       map[string]interface{}{"matchLabels": map[string]interface{}{"k8s-app": "kube-dns"}},
				}},
				"ports": []interface{}{map[string]interface{}{"protocol": "UDP", "port": int64(53)}},
			},
		},
	}
	return policy
}
