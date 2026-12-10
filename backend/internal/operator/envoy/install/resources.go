// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package install

import (
	"encoding/json"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
)

var ResourceGVKs = []schema.GroupVersionKind{{Group: "networking.istio.io", Version: "v1alpha3", Kind: "EnvoyFilter"}, {Group: "extensions.istio.io", Version: "v1alpha1", Kind: "WasmPlugin"}, {Group: "networking.istio.io", Version: "v1beta1", Kind: "ProxyConfig"}, {Group: "telemetry.istio.io", Version: "v1", Kind: "Telemetry"}, {Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy"}}

func init() { ResourceGVKs = append(ResourceGVKs, ProviderServiceGVK, ProviderRuleGVK) }

func DesiredResources(namespace, binding string, values map[string]string, cfg common.Config, inboundTLS ...bool) []*unstructured.Unstructured {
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
		ef := object(ResourceGVKs[0], namespace, binding+"-"+direction)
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
		ef.Object["spec"] = map[string]interface{}{"workloadSelector": map[string]interface{}{"labels": selector}, "configPatches": []interface{}{patch, ActiveSpanBridgePatch(context), OpaqueTCPDenyPatch(context), informationalResponseFencePatch(context)}}
		if direction == "outbound" {
			patches := ef.Object["spec"].(map[string]interface{})["configPatches"].([]interface{})
			ef.Object["spec"].(map[string]interface{})["configPatches"] = append(patches, LocalOriginPatch(context))
		}
		if direction == "inbound" && values["IOC_MCP_LOOPBACK_GUARD"] != "" {
			patches := ef.Object["spec"].(map[string]interface{})["configPatches"].([]interface{})
			ef.Object["spec"].(map[string]interface{})["configPatches"] = append(append(patches, MCPLoopbackPatch(contract.MCPLoopback{ListenerPort: 8002, BackendPort: 8001})...), mcpLoopbackAuthorityPatch(contract.MCPLoopback{ListenerPort: 8002, BackendPort: 8001}))
		}
		if direction == "inbound" && (len(inboundTLS) == 0 || inboundTLS[0]) {
			patches := ef.Object["spec"].(map[string]interface{})["configPatches"].([]interface{})
			ef.Object["spec"].(map[string]interface{})["configPatches"] = append(patches, freshInboundTLSPatch())
		}
		objects = append(objects, ef)
	}
	wasm := object(ResourceGVKs[1], namespace, binding+"-traceparent")
	wasm.Object["spec"] = map[string]interface{}{"selector": map[string]interface{}{"matchLabels": selector}, "url": "file:///etc/sidecar/wasm/ioc_traceparent.wasm", "sha256": cfg.Release.WasmSHA256, "phase": "AUTHN", "failStrategy": "FAIL_CLOSE", "priority": int64(100), "pluginConfig": map[string]interface{}{"mode": "preserve"}}
	objects = append(objects, wasm)
	environment := map[string]interface{}{}
	for key, value := range values {
		environment[key] = value
	}
	proxy := object(ResourceGVKs[2], namespace, binding+"-runtime")
	proxy.Object["spec"] = map[string]interface{}{"selector": map[string]interface{}{"matchLabels": selector}, "environmentVariables": environment}
	objects = append(objects, proxy)
	telemetry := object(ResourceGVKs[3], namespace, binding+"-telemetry")
	telemetry.Object["spec"] = map[string]interface{}{"selector": map[string]interface{}{"matchLabels": selector}, "tracing": []interface{}{map[string]interface{}{"providers": []interface{}{map[string]interface{}{"name": cfg.TelemetryProvider}}}}}
	objects = append(objects, telemetry, EgressFence(namespace, binding))
	for _, object := range objects {
		object.SetLabels(map[string]string{ownerLabel: binding})
	}
	return objects
}

// Native formatters read the HCM active span. Never construct a traceparent here:
// only the tracer knows its actual sampling flags and propagation format.
func ActiveSpanBridgePatch(context string) map[string]interface{} {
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
func LocalOriginPatch(context string) map[string]interface{} {
	patch := ActiveSpanBridgePatch(context)
	patch["patch"].(map[string]interface{})["value"] = map[string]interface{}{"name": "ioc.local_origin", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua", "inline_code": contract.LocalOriginLua}}
	return patch
}

// Envoy reports peerCertificateValidated=false for resumed sessions. The
// certificate-bound inbound gate requires a fresh verified client handshake;
// never substitute an asserted SAN for that validation result. This is emitted
// only for certificate-bound inbound profiles, whose qualification requires
// STRICT mesh TLS. Outbound-only and explicit insecure profiles need no patch.
// Istio FILTER_CHAIN matching ignores nested filter.name. Its supported ALPN
// selector requires every listed token, excluding raw TLS passthrough chains
// which have no existing TLS context to merge. Pinned Istio 1.30.2 semantics:
// https://github.com/istio/istio/blob/1.30.2/pilot/pkg/networking/core/envoyfilter/listener_patch.go
func freshInboundTLSPatch() map[string]interface{} {
	return map[string]interface{}{
		"applyTo": "FILTER_CHAIN",
		"match":   map[string]interface{}{"context": "SIDECAR_INBOUND", "listener": map[string]interface{}{"filterChain": map[string]interface{}{"transportProtocol": "tls", "applicationProtocols": "istio-http/1.0,istio-http/1.1,istio-h2"}}},
		"patch":   map[string]interface{}{"operation": "MERGE", "value": map[string]interface{}{"transport_socket": map[string]interface{}{"name": "envoy.transport_sockets.tls", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext", "disable_stateless_session_resumption": true, "disable_stateful_session_resumption": true}}}},
	}
}

const ownerLabel = "ioc.cisco.com/binding"

func object(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(gvk)
	o.SetNamespace(namespace)
	o.SetName(name)
	return o
}

// The Go encoder cannot authorize informational headers. Emit the safe default
// for every governed HCM. A proto3 scalar MERGE cannot reliably clear an
// inherited true, so active config_dump qualification also rejects that case.
func informationalResponseFencePatch(context string) map[string]interface{} {
	return map[string]interface{}{
		"applyTo": "NETWORK_FILTER",
		"match":   map[string]interface{}{"context": context, "listener": map[string]interface{}{"filterChain": map[string]interface{}{"filter": map[string]interface{}{"name": "envoy.filters.network.http_connection_manager"}}}},
		"patch":   map[string]interface{}{"operation": "MERGE", "value": map[string]interface{}{"name": "envoy.filters.network.http_connection_manager", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager", "proxy_100_continue": false}}},
	}
}
