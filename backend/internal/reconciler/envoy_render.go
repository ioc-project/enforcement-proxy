// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"net"
	"slices"
)

// This installation template contains filter/TLS plumbing only. Every cluster,
// route, rewrite and logical identity is generated from the deployment plan.
//
//go:embed templates/envoy-bootstrap.json
var envoyBootstrap []byte

func renderEnvoy(plan HTTPPlan, opts EnvoyOptions) []byte {
	var bootstrap map[string]any
	if err := json.Unmarshal(envoyBootstrap, &bootstrap); err != nil {
		panic("invalid embedded Envoy bootstrap")
	}
	resources := bootstrap["static_resources"].(map[string]any)
	listener := resources["listeners"].([]any)[0].(map[string]any)
	listener["address"].(map[string]any)["socket_address"].(map[string]any)["port_value"] = opts.ListenerPort
	hcm := listener["filter_chains"].([]any)[0].(map[string]any)["filters"].([]any)[0].(map[string]any)["typed_config"].(map[string]any)
	routes := make([]any, 0, len(plan.Routes))
	clusters := map[string]any{}
	for _, item := range plan.Routes {
		routes = append(routes, map[string]any{"match": map[string]any{"path": item.Path}, "route": map[string]any{"cluster": item.UpstreamCluster, "prefix_rewrite": item.Upstream.Path, "host_rewrite_literal": item.Upstream.Authority, "timeout": "240s"}})
		cluster := map[string]any{"name": item.UpstreamCluster, "type": "STRICT_DNS", "connect_timeout": "2s", "load_assignment": map[string]any{"cluster_name": item.UpstreamCluster, "endpoints": []any{map[string]any{"lb_endpoints": []any{map[string]any{"endpoint": map[string]any{"address": map[string]any{"socket_address": map[string]any{"address": item.Upstream.Host, "port_value": item.Upstream.Port}}}}}}}}}
		if item.Upstream.TLS {
			cluster["transport_socket"] = map[string]any{"name": "envoy.transport_sockets.tls", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext", "sni": item.Upstream.Host, "common_tls_context": map[string]any{"validation_context": map[string]any{"trusted_ca": map[string]any{"filename": "/etc/ssl/certs/ca-certificates.crt"}, "match_typed_subject_alt_names": []any{map[string]any{"san_type": "DNS", "matcher": map[string]any{"exact": item.Upstream.Host}}}}}}}
			if net.ParseIP(item.Upstream.Host) != nil {
				tls := cluster["transport_socket"].(map[string]any)["typed_config"].(map[string]any)
				delete(tls, "sni")
				tls["common_tls_context"].(map[string]any)["validation_context"].(map[string]any)["match_typed_subject_alt_names"].([]any)[0].(map[string]any)["san_type"] = "IP_ADDRESS"
			}
		}
		clusters[item.UpstreamCluster] = cluster
	}
	hcm["route_config"].(map[string]any)["virtual_hosts"].([]any)[0].(map[string]any)["routes"] = routes
	names := make([]string, 0, len(clusters))
	for name := range clusters {
		names = append(names, name)
	}
	slices.Sort(names)
	ordered := make([]any, 0, len(names))
	for _, name := range names {
		ordered = append(ordered, clusters[name])
	}
	resources["clusters"] = ordered
	specDigest := sha256.Sum256(plan.SidecarConfig)
	plugin, _ := json.Marshal(map[string]any{"spec_path": "/etc/envoy/sidecar-spec.yaml", "spec_sha256": hex.EncodeToString(specDigest[:]), "direction": "outbound", "activation_file": "/etc/ioc/control/control.json", "activation_epoch": opts.Epoch, "activation_generation": plan.Generation})
	for _, filter := range hcm["http_filters"].([]any) {
		entry := filter.(map[string]any)
		if entry["name"] == "envoy.filters.http.golang" {
			entry["typed_config"].(map[string]any)["plugin_config"].(map[string]any)["value"] = string(plugin)
		}
	}
	raw, _ := json.MarshalIndent(bootstrap, "", "  ")
	return raw
}
