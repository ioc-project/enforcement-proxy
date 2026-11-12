// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification_test

import (
	"testing"

	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
)

func TestQualifiedRedirectAnnotations(t *testing.T) {
	safe := map[string]string{"traffic.sidecar.istio.io/includeInboundPorts": "*", "traffic.sidecar.istio.io/includeOutboundIPRanges": "*", "traffic.sidecar.istio.io/excludeInboundPorts": "15020", "sidecar.istio.io/interceptionMode": "REDIRECT"}
	if err := qualification.ValidateQualifiedRedirectAnnotations(safe); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"traffic.sidecar.istio.io/excludeOutboundPorts":     "8080",
		"traffic.sidecar.istio.io/includeOutboundPorts":     "443",
		"traffic.sidecar.istio.io/excludeOutboundIPRanges":  "10.0.0.0/8",
		"traffic.sidecar.istio.io/includeOutboundIPRanges":  "127.0.0.0/8",
		"traffic.sidecar.istio.io/excludeInboundPorts":      "8080",
		"traffic.sidecar.istio.io/includeInboundPorts":      "443",
		"traffic.sidecar.istio.io/excludeInterfaces":        "eth0",
		"traffic.sidecar.istio.io/kubevirtInterfaces":       "eth0",
		"traffic.sidecar.istio.io/rerouteVirtualInterfaces": "eth0",
		"sidecar.istio.io/interceptionMode":                 "NONE",
		"sidecar.istio.io/bootstrapOverride":                "owner-config",
		"inject.istio.io/templates":                         "other",
		"proxy.istio.io/config":                             "interceptionMode: NONE",
	} {
		t.Run(key, func(t *testing.T) {
			if qualification.ValidateQualifiedRedirectAnnotations(map[string]string{key: value}) == nil {
				t.Fatal("redirect override accepted")
			}
		})
	}
	for _, key := range []string{"traffic.sidecar.istio.io/includeInboundPorts", "traffic.sidecar.istio.io/includeOutboundIPRanges", "sidecar.istio.io/interceptionMode", "inject.istio.io/templates"} {
		if qualification.ValidateQualifiedRedirectAnnotations(map[string]string{key: ""}) == nil {
			t.Fatalf("explicit empty interception setting accepted: %s", key)
		}
	}

	for _, raw := range []string{`proxyMetadata: {ISTIO_META_INTERCEPTION_MODE: NONE}`, `customConfigFile: /tmp/owner-bootstrap`, `binaryPath: /tmp/owner-proxy`, `proxyBootstrapTemplatePath: /tmp/owner-template`} {
		if qualification.ValidateQualifiedRedirectAnnotations(map[string]string{"proxy.istio.io/config": raw}) == nil {
			t.Fatalf("proxy steering override accepted: %s", raw)
		}
	}
}
