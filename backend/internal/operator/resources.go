// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"encoding/json"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var resourceGVKs = []schema.GroupVersionKind{{Group: "networking.istio.io", Version: "v1alpha3", Kind: "EnvoyFilter"}, {Group: "extensions.istio.io", Version: "v1alpha1", Kind: "WasmPlugin"}, {Group: "networking.istio.io", Version: "v1beta1", Kind: "ProxyConfig"}, {Group: "telemetry.istio.io", Version: "v1", Kind: "Telemetry"}}

func desiredResources(namespace, binding string, values map[string]string, cfg Config, inboundTLS ...bool) []*unstructured.Unstructured {
	selector := map[string]interface{}{ownerLabel: binding}
	objects := []*unstructured.Unstructured{}
	for _, direction := range []string{"inbound", "outbound"} {
		context := "SIDECAR_INBOUND"
		if direction == "outbound" {
			context = "SIDECAR_OUTBOUND"
		}
		pluginValues := map[string]interface{}{"spec_sha256": cfg.ProfileSHA256, "spec_path": "/etc/sidecar/profile/sidecar-spec.yaml", "direction": direction, "active_span_bridge": true, "local_workload_binding": direction == "outbound"}
		if cfg.RuntimeActivation != nil {
			pluginValues["activation_kubernetes"] = cfg.RuntimeActivation
		}
		plugin, _ := json.Marshal(pluginValues)
		ef := Object(resourceGVKs[0], namespace, binding+"-"+direction)
		typedConfig := map[string]interface{}{
			"@type":      "type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config",
			"library_id": "ioc-sidecar-core", "library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core",
			"plugin_config": map[string]interface{}{"@type": "type.googleapis.com/google.protobuf.StringValue", "value": string(plugin)},
		}
		match := map[string]interface{}{"context": context, "listener": map[string]interface{}{
			"filterChain": map[string]interface{}{"filter": map[string]interface{}{
				"name": "envoy.filters.network.http_connection_manager", "subFilter": map[string]interface{}{"name": "envoy.filters.http.router"},
			}},
		}}
		patch := map[string]interface{}{"applyTo": "HTTP_FILTER", "match": match, "patch": map[string]interface{}{
			"operation": "INSERT_BEFORE", "value": map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": typedConfig},
		}}
		ef.Object["spec"] = map[string]interface{}{"workloadSelector": map[string]interface{}{"labels": selector}, "configPatches": []interface{}{patch, activeSpanBridgePatch(context)}}
		if direction == "outbound" {
			patches := ef.Object["spec"].(map[string]interface{})["configPatches"].([]interface{})
			ef.Object["spec"].(map[string]interface{})["configPatches"] = append(patches, localOriginPatch(context))
		}
		if direction == "inbound" && values["IOC_MCP_LOOPBACK_GUARD"] != "" {
			patches := ef.Object["spec"].(map[string]interface{})["configPatches"].([]interface{})
			ef.Object["spec"].(map[string]interface{})["configPatches"] = append(append(patches, mcpLoopbackPatch(mcpLoopback{ListenerPort: 8002, BackendPort: 8001})...), mcpLoopbackAuthorityPatch(mcpLoopback{ListenerPort: 8002, BackendPort: 8001}))
		}
		if direction == "inbound" && (len(inboundTLS) == 0 || inboundTLS[0]) {
			patches := ef.Object["spec"].(map[string]interface{})["configPatches"].([]interface{})
			ef.Object["spec"].(map[string]interface{})["configPatches"] = append(patches, freshInboundTLSPatch())
		}
		objects = append(objects, ef)
	}
	wasm := Object(resourceGVKs[1], namespace, binding+"-traceparent")
	wasm.Object["spec"] = map[string]interface{}{"selector": map[string]interface{}{"matchLabels": selector}, "url": "file:///etc/sidecar/wasm/ioc_traceparent.wasm", "sha256": cfg.Release.WasmSHA256, "phase": "AUTHN", "priority": int64(100), "pluginConfig": map[string]interface{}{"mode": "preserve"}}
	objects = append(objects, wasm)
	environment := map[string]interface{}{}
	for key, value := range values {
		environment[key] = value
	}
	proxy := Object(resourceGVKs[2], namespace, binding+"-runtime")
	proxy.Object["spec"] = map[string]interface{}{"selector": map[string]interface{}{"matchLabels": selector}, "environmentVariables": environment}
	objects = append(objects, proxy)
	telemetry := Object(resourceGVKs[3], namespace, binding+"-telemetry")
	telemetry.Object["spec"] = map[string]interface{}{"selector": map[string]interface{}{"matchLabels": selector}, "tracing": []interface{}{map[string]interface{}{"providers": []interface{}{map[string]interface{}{"name": cfg.TelemetryProvider}}}}}
	objects = append(objects, telemetry)
	for _, object := range objects {
		object.SetLabels(map[string]string{ownerLabel: binding})
	}
	return objects
}

// Native formatters read the HCM active span. Never construct a traceparent here:
// only the tracer knows its actual sampling flags and propagation format.
func activeSpanBridgePatch(context string) map[string]interface{} {
	mutations := []interface{}{}
	for _, item := range []struct{ key, format string }{{"x-ioc-active-trace-id", "%TRACE_ID%"}, {"x-ioc-active-span-id", "%SPAN_ID%"}} {
		mutations = append(mutations, map[string]interface{}{"append": map[string]interface{}{
			"header":        map[string]interface{}{"key": item.key, "value": item.format},
			"append_action": "OVERWRITE_IF_EXISTS_OR_ADD", "keep_empty_value": true,
		}})
	}
	return map[string]interface{}{"applyTo": "HTTP_FILTER", "match": map[string]interface{}{
		"context": context, "listener": map[string]interface{}{"filterChain": map[string]interface{}{"filter": map[string]interface{}{
			"name": "envoy.filters.network.http_connection_manager", "subFilter": map[string]interface{}{"name": "envoy.filters.http.golang"},
		}}},
	}, "patch": map[string]interface{}{"operation": "INSERT_BEFORE", "value": map[string]interface{}{
		"name": "ioc.active_span_bridge", "typed_config": map[string]interface{}{
			"@type":     "type.googleapis.com/envoy.extensions.filters.http.header_mutation.v3.HeaderMutation",
			"mutations": map[string]interface{}{"request_mutations": mutations},
		},
	}}}
}

// Direct connection state is copied into native metadata, never HTTP headers.
func localOriginPatch(context string) map[string]interface{} {
	patch := activeSpanBridgePatch(context)
	patch["patch"].(map[string]interface{})["value"] = map[string]interface{}{"name": "ioc.local_origin", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua", "inline_code": localOriginLua}}
	return patch
}

const localOriginLua = `function envoy_on_request(h)
 h:streamInfo():dynamicMetadata():set("ioc.local_origin", "direct_remote", h:streamInfo():downstreamDirectRemoteAddress())
end`

// Envoy reports peerCertificateValidated=false for resumed sessions. The
// certificate-bound inbound gate requires a fresh verified client handshake;
// never substitute an asserted SAN for that validation result. This is emitted
// only for certificate-bound inbound profiles, whose qualification requires
// STRICT mesh TLS. Outbound-only and explicit insecure profiles need no patch.
func freshInboundTLSPatch() map[string]interface{} {
	return map[string]interface{}{
		"applyTo": "FILTER_CHAIN",
		"match":   map[string]interface{}{"context": "SIDECAR_INBOUND", "listener": map[string]interface{}{"filterChain": map[string]interface{}{"transportProtocol": "tls"}}},
		"patch":   map[string]interface{}{"operation": "MERGE", "value": map[string]interface{}{"transport_socket": map[string]interface{}{"name": "envoy.transport_sockets.tls", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext", "disable_stateless_session_resumption": true, "disable_stateful_session_resumption": true}}}},
	}
}
