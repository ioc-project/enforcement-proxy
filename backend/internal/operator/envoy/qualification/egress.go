// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification

import (
	"encoding/json"
)

// ValidEgressContainment examines active listeners, never warming/draining
// intent. All active forwarding chains must terminate in the protected HTTP manager
// (independently qualified by ValidFilterChains) or an empty BlackHoleCluster.
// Unknown network filters fail closed rather than asserting they cannot forward.
func ValidEgressContainment(raw []byte, bindings ...string) bool {
	binding := ""
	if len(bindings) > 0 {
		binding = bindings[0]
	}
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	valid, blackhole, outbound, tcp := true, false, false, false
	loadedWasm := activeTraceparentExtensions(root, binding)
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, child := range v {
				walk(child)
			}
		case map[string]any:
			if nativeConfigType(v) == "type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions" && (v["@type"] != "type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions" || len(arr(v, "http_filters", "httpFilters")) > 0) {
				valid = false
			}
			// Router-created shadow requests and internal redirects would be
			// additional destinations outside the held request's CF admission.
			for _, key := range []string{"request_mirror_policies", "requestMirrorPolicies", "cluster_specifier_plugins", "clusterSpecifierPlugins", "upstream_http_filters", "upstreamHttpFilters"} {
				if len(arr(v, key)) > 0 {
					valid = false
				}
			}
			for _, key := range []string{"internal_redirect_policy", "internalRedirectPolicy", "inline_cluster_specifier_plugin", "inlineClusterSpecifierPlugin"} {
				if obj(v, key) != nil {
					valid = false
				}
			}
			for _, key := range []string{"cluster_specifier_plugin", "clusterSpecifierPlugin"} {
				if value, _ := v[key].(string); value != "" {
					valid = false
				}
			}
			for _, key := range []string{"typed_per_filter_config", "typedPerFilterConfig"} {
				for name := range obj(v, key) {
					if protectedHTTPFilterName(name, binding) {
						valid = false
					}
				}
			}
			if v["name"] == "BlackHoleCluster" && v["type"] == "STATIC" {
				safe := true
				for _, k := range []string{"load_assignment", "loadAssignment"} {
					if a, ok := v[k].(map[string]any); ok {
						endpoints, _ := a["endpoints"].([]any)
						if len(endpoints) > 0 {
							safe = false
						}
					}
				}
				if _, found := v["cluster_type"]; found {
					safe = false
				}
				if _, found := v["clusterType"]; found {
					safe = false
				}
				if safe {
					blackhole = true
				} else {
					valid = false
				}
			}
			direction := v["traffic_direction"]
			if direction == nil {
				direction = v["trafficDirection"]
			}
			// UDP/QUIC listeners and listener extensions can originate proxy-owned
			// traffic, including tunnelling over TCP. Pod UDP egress policy alone
			// cannot qualify them. This profile admits only pinned TCP inspectors.
			_, udpSnake := v["udp_listener_config"]
			_, udpCamel := v["udpListenerConfig"]
			socket := obj(obj(v, "address"), "socket_address", "socketAddress")
			if udpSnake || udpCamel || socket["protocol"] == "UDP" {
				valid = false
			}
			for _, l := range arr(v, "listener_filters", "listenerFilters") {
				l, ok := l.(map[string]any)
				if !ok {
					valid = false
					continue
				}
				name, _ := l["name"].(string)
				typed := obj(l, "typed_config", "typedConfig")
				expected := ""
				switch name {
				case "envoy.filters.listener.original_dst":
					expected = "type.googleapis.com/envoy.extensions.filters.listener.original_dst.v3.OriginalDst"
				case "envoy.filters.listener.http_inspector":
					expected = "type.googleapis.com/envoy.extensions.filters.listener.http_inspector.v3.HttpInspector"
				case "envoy.filters.listener.tls_inspector":
					expected = "type.googleapis.com/envoy.extensions.filters.listener.tls_inspector.v3.TlsInspector"
				}
				if expected == "" || typed["@type"] != expected {
					valid = false
				}
			}
			_, snakeListener := v["filter_chains"]
			_, camelListener := v["filterChains"]
			_, defaultSnake := v["default_filter_chain"]
			_, defaultCamel := v["defaultFilterChain"]
			if direction == "OUTBOUND" {
				outbound = true
			}
			if snakeListener || camelListener || defaultSnake || defaultCamel {
				var chains []any
				for _, key := range []string{"filter_chains", "filterChains"} {
					if c, ok := v[key].([]any); ok {
						chains = append(chains, c...)
					}
				}
				for _, key := range []string{"default_filter_chain", "defaultFilterChain"} {
					if c, ok := v[key].(map[string]any); ok {
						chains = append(chains, c)
					}
				}
				if len(chains) == 0 {
					valid = false
				}
				for _, c := range chains {
					chain, ok := c.(map[string]any)
					if !ok {
						valid = false
						continue
					}
					filters, _ := chain["filters"].([]any)
					if len(filters) == 0 {
						valid = false
					}
					for i, f := range filters {
						filter, ok := f.(map[string]any)
						if !ok {
							valid = false
							continue
						}
						name, _ := filter["name"].(string)
						switch name {
						case "envoy.filters.network.http_connection_manager":
							if i != len(filters)-1 || (!httpGoverned(filter, binding, loadedWasm) && !safeOperationalHTTP(v, filter, root)) {
								valid = false
							}
						case "envoy.filters.network.tcp_proxy":
							tcp = true
							cfg, _ := filter["typed_config"].(map[string]any)
							if cfg == nil {
								cfg, _ = filter["typedConfig"].(map[string]any)
							}
							if i != len(filters)-1 || cfg["cluster"] != "BlackHoleCluster" || cfg["@type"] != "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy" {
								valid = false
							}
							for key := range cfg {
								switch key {
								case "@type", "cluster", "stat_prefix", "statPrefix":
								default:
									valid = false
								}
							}
						case "envoy.filters.network.rbac":
							if !tlsBlackholeOnly(chain) || !safeBlackholeRBAC(filter) {
								valid = false
							}
						default:
							// This pinned native Istio metadata filter cannot open upstream
							// connections. Any other network extension needs separate qualification.
							typed := obj(filter, "typed_config", "typedConfig")
							expectedType := ""
							switch name {
							case "istio.metadata_exchange":
								expectedType = "type.googleapis.com/envoy.tcp.metadataexchange.config.MetadataExchange"
							case "istio.stats":
								expectedType = "type.googleapis.com/stats.PluginConfig"
							}
							if expectedType == "" || nativeConfigType(typed) != expectedType {
								valid = false
							}
						}
					}
				}
			}
			for key, child := range v {
				switch key {
				case "warming_state", "warmingState", "draining_state", "drainingState", "error_state", "errorState", "dynamic_warming_clusters", "dynamicWarmingClusters":
					continue
				}
				walk(child)
			}
		}
	}
	walk(root)
	return valid && blackhole && outbound && tcp
}

// Every HTTP exit must run the protected Go chain. Finding a protected manager
// elsewhere in the dump does not qualify an additional router-only listener.
func httpGoverned(filter map[string]any, binding string, loadedWasm map[string]bool) bool {
	cfg, _ := filter["typed_config"].(map[string]any)
	if cfg == nil {
		cfg, _ = filter["typedConfig"].(map[string]any)
	}
	if cfg["@type"] != "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager" {
		return false
	}
	filters, _ := cfg["http_filters"].([]any)
	if filters == nil {
		filters, _ = cfg["httpFilters"].([]any)
	}
	count := 0
	for _, f := range filters {
		f, ok := f.(map[string]any)
		if !ok {
			return false
		}
		if !safeHTTPFilter(f, binding, loadedWasm) {
			return false
		}
		if f["name"] != "envoy.filters.http.golang" {
			continue
		}
		count++
		typed, _ := f["typed_config"].(map[string]any)
		if typed == nil {
			typed, _ = f["typedConfig"].(map[string]any)
		}
		plugin, _ := typed["plugin_config"].(map[string]any)
		if plugin == nil {
			plugin, _ = typed["pluginConfig"].(map[string]any)
		}
		raw, _ := plugin["value"].(string)
		var reference struct {
			Direction string `json:"direction"`
			Local     bool   `json:"local_workload_binding"`
		}
		if json.Unmarshal([]byte(raw), &reference) != nil || (reference.Direction != "outbound" && reference.Direction != "inbound") || reference.Local != (reference.Direction == "outbound") {
			return false
		}
	}
	return count == 1
}
