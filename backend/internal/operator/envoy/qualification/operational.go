// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package qualification

import (
	"net/netip"
	"reflect"
)

func obj(m map[string]any, names ...string) map[string]any {
	for _, n := range names {
		if v, ok := m[n].(map[string]any); ok {
			return v
		}
	}
	return nil
}
func arr(m map[string]any, names ...string) []any {
	for _, n := range names {
		if v, ok := m[n].([]any); ok {
			return v
		}
	}
	return nil
}
func number(m map[string]any, names ...string) float64 {
	for _, n := range names {
		if v, ok := m[n].(float64); ok {
			return v
		}
	}
	return 0
}

// The pinned Istio bootstrap has two unclassified local operational listeners.
// Admit their complete fixed route/cluster envelopes, not merely listener names
// or ports. See Istio 1.30.2 tools/packaging/common/envoy_bootstrap.json. Other
// ungoverned HTTP managers, including ones marked INBOUND, fail qualification.
func safeOperationalHTTP(listener, filter map[string]any, root any) bool {
	socket := obj(obj(listener, "address"), "socket_address", "socketAddress")
	port := number(socket, "port_value", "portValue")
	cluster, path, localPort := "", "", float64(0)
	switch port {
	case 15090:
		cluster, path, localPort = "prometheus_stats", "/stats/prometheus", 15000
	case 15021:
		cluster, path, localPort = "agent", "/healthz/ready", 15020
	default:
		return false
	}
	chains := arr(listener, "filter_chains", "filterChains")
	if len(chains) != 1 || obj(listener, "default_filter_chain", "defaultFilterChain") != nil {
		return false
	}
	chain, _ := chains[0].(map[string]any)
	if len(arr(chain, "filters")) != 1 {
		return false
	}
	cfg := obj(filter, "typed_config", "typedConfig")
	if cfg["@type"] != "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager" {
		return false
	}
	filters := arr(cfg, "http_filters", "httpFilters")
	if port == 15090 && len(filters) == 4 {
		if !pinnedStatsCompressors(filters[:3]) {
			return false
		}
		filters = filters[3:]
	}
	if len(filters) != 1 {
		return false
	}
	router, _ := filters[0].(map[string]any)
	routerConfig := obj(router, "typed_config", "typedConfig")
	if router["name"] != "envoy.filters.http.router" || router["disabled"] == true || routerConfig["@type"] != "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router" || len(routerConfig) != 1 {
		return false
	}
	hosts := arr(obj(cfg, "route_config", "routeConfig"), "virtual_hosts", "virtualHosts")
	if len(hosts) != 1 {
		return false
	}
	host, _ := hosts[0].(map[string]any)
	routes := arr(host, "routes")
	if len(routes) != 1 {
		return false
	}
	route, _ := routes[0].(map[string]any)
	match := obj(route, "match")
	if match["prefix"] != path || len(match) != 1 {
		return false
	}
	action := obj(route, "route")
	if action["cluster"] != cluster || len(action) != 1 {
		return false
	}
	return localOperationalCluster(root, cluster, localPort)
}

func localOperationalCluster(root any, name string, port float64) bool {
	found, valid := false, true
	var walk func(any)
	walk = func(value any) {
		switch v := value.(type) {
		case []any:
			for _, c := range v {
				walk(c)
			}
		case map[string]any:
			if v["name"] == name && v["type"] != nil {
				found = true
				if v["type"] != "STATIC" {
					valid = false
				}
				endpoints := arr(obj(v, "load_assignment", "loadAssignment"), "endpoints")
				if len(endpoints) != 1 {
					valid = false
				}
				for _, e := range endpoints {
					e, _ := e.(map[string]any)
					lb := arr(e, "lb_endpoints", "lbEndpoints")
					if len(lb) != 1 {
						valid = false
					}
					for _, p := range lb {
						p, _ := p.(map[string]any)
						socket := obj(obj(obj(p, "endpoint"), "address"), "socket_address", "socketAddress")
						address, _ := socket["address"].(string)
						ip, err := netip.ParseAddr(address)
						if err != nil || !ip.IsLoopback() || number(socket, "port_value", "portValue") != port {
							valid = false
						}
					}
				}
			}
			for k, c := range v {
				switch k {
				case "warming_state", "warmingState", "draining_state", "drainingState", "dynamic_warming_clusters", "dynamicWarmingClusters":
					continue
				}
				walk(c)
			}
		}
	}
	walk(root)
	return found && valid
}

// The pinned bootstrap compresses only local metrics responses using these
// three built-in libraries. No request processing or external extension is
// admitted, and the caller still verifies the exact local route/cluster.
func pinnedStatsCompressors(filters []any) bool {
	if len(filters) != 3 {
		return false
	}
	contentTypes := []any{"text/plain", "application/vnd.google.protobuf", "application/openmetrics-text", "application/openmetrics-protobuf"}
	for i, alg := range []struct{ name, typ string }{{"brotli", "Brotli"}, {"zstd", "Zstd"}, {"gzip", "Gzip"}} {
		f, ok := filters[i].(map[string]any)
		if !ok || len(f) != 2 || f["name"] != "envoy.filters.http.compressor."+alg.name {
			return false
		}
		cfg := obj(f, "typed_config", "typedConfig")
		if len(cfg) != 3 || cfg["@type"] != "type.googleapis.com/envoy.extensions.filters.http.compressor.v3.Compressor" {
			return false
		}
		library := obj(cfg, "compressor_library", "compressorLibrary")
		typed := obj(library, "typed_config", "typedConfig")
		if len(library) != 2 || library["name"] != "stats_"+alg.name || len(typed) != 1 || typed["@type"] != "type.googleapis.com/envoy.extensions.compression."+alg.name+".compressor.v3."+alg.typ {
			return false
		}
		response := obj(cfg, "response_direction_config", "responseDirectionConfig")
		common := obj(response, "common_config", "commonConfig")
		if len(response) != 1 || len(common) != 1 || !reflect.DeepEqual(arr(common, "content_type", "contentType"), contentTypes) {
			return false
		}
	}
	return true
}
