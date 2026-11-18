// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package qualification

import contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"

func protectedHTTPFilterName(name, binding string) bool {
	return name == "envoy.filters.http.golang" || name == "ioc.local_origin" || name == "ioc.active_span_bridge" || binding != "" && traceparentFilterName(name, binding)
}

// An earlier request-processing extension can originate proxy-owned requests
// before Go runs. Qualify only the fixed local chain and native non-forwarding
// Istio filters. Additional Lua/Wasm/ext_proc/ext_authz/forwarders require a new
// explicit integration; installing Go later in their chain is insufficient.
func safeHTTPFilter(filter map[string]any, binding string, loadedWasm map[string]bool) bool {
	name, _ := filter["name"].(string)
	typed := obj(filter, "typed_config", "typedConfig")
	if filter["disabled"] == true {
		return false
	}
	expected := ""
	switch name {
	case "envoy.filters.http.golang":
		expected = "type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config"
	case "envoy.filters.http.router":
		expected = "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"
	case "ioc.active_span_bridge":
		return ValidActiveSpanBridge(filter)
	case "ioc.local_origin":
		for key := range typed {
			switch key {
			case "@type", "inline_code", "inlineCode":
			default:
				return false
			}
		}
		code, _ := typed["inline_code"].(string)
		if code == "" {
			code, _ = typed["inlineCode"].(string)
		}
		return typed["@type"] == "type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua" && code == contract.LocalOriginLua
	case "istio.metadata_exchange":
		expected = "type.googleapis.com/io.istio.http.peer_metadata.Config"
	case "istio.stats":
		expected = "type.googleapis.com/stats.PluginConfig"
	case "istio.alpn":
		expected = "type.googleapis.com/istio.envoy.config.filter.http.alpn.v2alpha1.FilterConfig"
	case "envoy.filters.http.rbac":
		expected = "type.googleapis.com/envoy.extensions.filters.http.rbac.v3.RBAC"
	case "envoy.filters.http.cors":
		expected = "type.googleapis.com/envoy.extensions.filters.http.cors.v3.Cors"
	case "envoy.filters.http.fault":
		expected = "type.googleapis.com/envoy.extensions.filters.http.fault.v3.HTTPFault"
	case "envoy.filters.http.grpc_stats":
		expected = "type.googleapis.com/envoy.extensions.filters.http.grpc_stats.v3.FilterConfig"
	case "envoy.filters.http.grpc_web":
		expected = "type.googleapis.com/envoy.extensions.filters.http.grpc_web.v3.GrpcWeb"
	default:
		if binding == "" || !traceparentFilterName(name, binding) {
			return false
		}
		// ECDS code/configuration is resolved and verified against this binding by
		// ValidFilterChains. Inline instances must carry the same pinned artifact.
		if discovery := obj(filter, "config_discovery", "configDiscovery"); discovery != nil {
			// A fallback can become executable without replacing the listener.
			// This protected profile uses fail-closed ECDS, never alternate code.
			if obj(discovery, "default_config", "defaultConfig") != nil {
				return false
			}
			return loadedWasm[name]
		}
		return typed["@type"] == "type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm" && wasmFileLoaded(filter) && wasmPreservesContext(filter)
	}
	return nativeConfigType(typed) == expected
}

// Istio wraps some compiled native extension configs in TypedStruct. Accept
// only their exact effective native type, never a wrapped Lua/Wasm alternative.
func nativeConfigType(typed map[string]any) string {
	typ, _ := typed["@type"].(string)
	if typ == "type.googleapis.com/udpa.type.v1.TypedStruct" || typ == "type.googleapis.com/xds.type.v3.TypedStruct" {
		effective, _ := typed["type_url"].(string)
		if effective == "" {
			effective, _ = typed["typeUrl"].(string)
		}
		return effective
	}
	return typ
}

// Resolve every used ECDS instance by its exact active name, so a second
// traceparent-like alias cannot load unrelated code beside the pinned instance.
func activeTraceparentExtensions(root any, binding string) map[string]bool {
	loadedWasm := map[string]bool{}
	// Istio 1.30 translates WasmPlugin to an ECDS TrafficExtension. Resolve
	// the active extension, not merely the listener's discovery/name reference.
	var extensions func(interface{})
	extensions = func(value interface{}) {
		switch v := value.(type) {
		case map[string]interface{}:
			for key, child := range v {
				if key == "warming_state" || key == "warmingState" || key == "draining_state" || key == "drainingState" || key == "error_state" || key == "errorState" {
					continue
				}
				if key == "ecds_filter" || key == "ecdsFilter" {
					filter, _ := child.(map[string]interface{})
					name, _ := filter["name"].(string)
					typed, _ := filter["typed_config"].(map[string]interface{})
					if typed == nil {
						typed, _ = filter["typedConfig"].(map[string]interface{})
					}
					if traceparentFilterName(name, binding) {
						safe := typed["@type"] == "type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm" && wasmFileLoaded(filter) && wasmPreservesContext(filter)
						if previous, exists := loadedWasm[name]; exists {
							safe = safe && previous
						}
						loadedWasm[name] = safe
					}
				}
				extensions(child)
			}
		case []interface{}:
			for _, child := range v {
				extensions(child)
			}
		}
	}
	extensions(root)
	return loadedWasm
}
