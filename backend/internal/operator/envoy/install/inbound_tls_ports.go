// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package install

import (
	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sort"
	"strconv"
	"strings"
)

// InboundTLSPortResources also covers Istio's destination-specific TLS HTTP
// chains, which do not advertise the mesh ALPN list. Only certificate-bound
// inbound application clusters nominate ports; opaque catch-all chains have no
// destination port and must retain their existing transport socket.
func InboundTLSPortResources(namespace, binding string, spec envoy.SidecarSpec) []*unstructured.Unstructured {
	if spec.Mediation == nil || spec.Mediation.Inbound == nil {
		return nil
	}
	ports := map[int]bool{}
	add := func(cluster, san string) {
		parts := strings.Split(cluster, "|")
		if san == "" || len(parts) != 4 || parts[0] != "inbound" || parts[2] != "" || parts[3] != "" {
			return
		}
		port, err := strconv.Atoi(parts[1])
		if err == nil && port > 0 && port < 65536 {
			ports[port] = true
		}
	}
	for _, route := range spec.Mediation.Inbound.Routes {
		add(route.UpstreamCluster, route.SourceURISAN)
	}
	for _, route := range spec.Mediation.Inbound.ControlRoutes {
		add(route.UpstreamCluster, route.SourceURISAN)
	}
	if len(ports) == 0 {
		return nil
	}
	ordered := make([]int, 0, len(ports))
	for port := range ports {
		ordered = append(ordered, port)
	}
	sort.Ints(ordered)
	patches := []interface{}{}
	for _, port := range ordered {
		patch := freshInboundTLSPatch()
		match := patch["match"].(map[string]interface{})["listener"].(map[string]interface{})["filterChain"].(map[string]interface{})
		delete(match, "applicationProtocols")
		match["destinationPort"] = int64(port)
		patches = append(patches, patch)
	}
	object := object(ResourceGVKs[0], namespace, binding+"-inbound-tls-ports")
	object.SetLabels(map[string]string{ownerLabel: binding})
	object.Object["spec"] = map[string]interface{}{"workloadSelector": map[string]interface{}{"labels": map[string]interface{}{ownerLabel: binding}}, "configPatches": patches}
	return []*unstructured.Unstructured{object}
}
