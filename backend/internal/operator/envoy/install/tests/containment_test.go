// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package install_test

import (
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"testing"
)

func TestProtectedOutboundRejectsOpaqueTCPAndRestrictsUDP(t *testing.T) {
	blackhole, fence := false, false
	for _, o := range install.DesiredResources("team", "binding", nil, common.Config{}) {
		if o.GetName() == "binding-outbound" {
			patches, _, _ := unstructured.NestedSlice(o.Object, "spec", "configPatches")
			for _, p := range patches {
				m := p.(map[string]interface{})
				name, _, _ := unstructured.NestedString(m, "match", "listener", "filterChain", "filter", "name")
				cluster, _, _ := unstructured.NestedString(m, "patch", "value", "typed_config", "cluster")
				if name == "envoy.filters.network.tcp_proxy" && cluster == "BlackHoleCluster" {
					blackhole = true
				}
			}
		}
		if o.GetKind() == "NetworkPolicy" {
			rules, _, _ := unstructured.NestedSlice(o.Object, "spec", "egress")
			if len(rules) != 2 {
				t.Fatal("missing exact egress fence")
			}
			ports, _, _ := unstructured.NestedSlice(rules[0].(map[string]interface{}), "ports")
			if len(ports) != 1 || ports[0].(map[string]interface{})["protocol"] != "TCP" {
				t.Fatal("TCP must remain intercepted by the qualified proxy")
			}
			dns := rules[1].(map[string]interface{})
			dnsPorts, _, _ := unstructured.NestedSlice(dns, "ports")
			if len(dnsPorts) != 1 || dnsPorts[0].(map[string]interface{})["protocol"] != "UDP" || dnsPorts[0].(map[string]interface{})["port"] != int64(53) {
				t.Fatal("only selected DNS may use UDP")
			}
			peers, _, _ := unstructured.NestedSlice(dns, "to")
			if len(peers) != 1 {
				t.Fatal("DNS peer must be exact")
			}
			peer := peers[0].(map[string]interface{})
			ns, _, _ := unstructured.NestedString(peer, "namespaceSelector", "matchLabels", "kubernetes.io/metadata.name")
			app, _, _ := unstructured.NestedString(peer, "podSelector", "matchLabels", "k8s-app")
			if ns != "kube-system" || app != "kube-dns" {
				t.Fatal("DNS allowance broadened")
			}
			fence = true
		}
	}
	if !blackhole || !fence {
		t.Fatalf("missing opaque TCP rejection (%v) or UDP fence (%v)", blackhole, fence)
	}
}
