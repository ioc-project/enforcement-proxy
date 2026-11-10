// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification_test

import (
	"encoding/json"
	"strings"
	"testing"

	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func TestRuntimeGateProofIgnoresBinaryExtensionCatalogButRejectsMalformedActiveFilter(t *testing.T) {
	expected := runtimegate.KubernetesConfig{Namespace: "team", Binding: "binding", BindingUID: "binding-uid", Epoch: "installation:binding-uid", Generation: "generation", PodUIDPath: "/etc/sidecar/pod/uid", TokenPath: "/etc/sidecar/api/token", CAPath: "/etc/sidecar/api/ca.crt"}
	digest := strings.Repeat("a", 64)
	filter := func(direction string) map[string]interface{} {
		reference, _ := json.Marshal(map[string]interface{}{"spec_path": "/etc/sidecar/profile/sidecar-spec.yaml", "spec_sha256": digest, "direction": direction, "activation_kubernetes": expected})
		return map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config", "plugin_config": map[string]interface{}{"@type": "type.googleapis.com/google.protobuf.StringValue", "value": string(reference)}}}
	}
	catalog := map[string]interface{}{"name": "envoy.filters.http.golang", "category": "envoy.filters.http", "type_urls": []interface{}{"envoy.extensions.filters.http.golang.v3alpha.Config", "envoy.extensions.filters.http.golang.v3alpha.ConfigsPerRoute"}}
	active := []interface{}{filter("inbound"), filter("outbound")}
	dump := map[string]interface{}{"bootstrap": map[string]interface{}{"node": map[string]interface{}{"extensions": []interface{}{catalog}}}, "active_state": map[string]interface{}{"filters": active}}
	raw, _ := json.Marshal(dump)
	if !qualification.ValidRuntimeGateDump(raw, expected, digest) {
		t.Fatal("binary extension catalog was mistaken for an active malformed filter")
	}
	dump["active_state"].(map[string]interface{})["filters"] = append(active, map[string]interface{}{"name": "envoy.filters.http.golang"})
	raw, _ = json.Marshal(dump)
	if qualification.ValidRuntimeGateDump(raw, expected, digest) {
		t.Fatal("malformed active Go filter was ignored")
	}
}
