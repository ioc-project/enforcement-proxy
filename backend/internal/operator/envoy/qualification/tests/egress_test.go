// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package qualification_test

import (
	"encoding/json"
	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	"testing"
)

func TestEgressQualificationRejectsUnmediatedForwarding(t *testing.T) {
	for _, tc := range []struct {
		name, cluster, filter string
		want                  bool
	}{
		{"blackhole", "BlackHoleCluster", "envoy.filters.network.tcp_proxy", true},
		{"passthrough", "PassthroughCluster", "envoy.filters.network.tcp_proxy", false},
		{"direct service", "outbound|443||provider", "envoy.filters.network.tcp_proxy", false},
		{"unknown network filter", "BlackHoleCluster", "unqualified.forwarder", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := map[string]any{"configs": []any{map[string]any{"dynamic_listeners": []any{map[string]any{"active_state": map[string]any{"listener": map[string]any{"name": "virtualOutbound", "traffic_direction": "OUTBOUND", "filter_chains": []any{map[string]any{"filters": []any{map[string]any{"name": tc.filter, "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy", "cluster": tc.cluster}}}}}}}}}}, map[string]any{"static_clusters": []any{map[string]any{"cluster": map[string]any{"name": "BlackHoleCluster", "type": "STATIC"}}}}}}
			raw, _ := json.Marshal(root)
			if got := qualification.ValidEgressContainment(raw); got != tc.want {
				t.Fatalf("qualification=%v want %v", got, tc.want)
			}
		})
	}
	if qualification.ValidEgressContainment([]byte(`{}`)) {
		t.Fatal("empty observation qualified")
	}
}

func TestEveryListenerMustEnforceHTTPAndOpaquePolicy(t *testing.T) {
	for _, direction := range []string{"OUTBOUND", "INBOUND", "UNSPECIFIED", ""} {
		t.Run(direction, func(t *testing.T) {
			root := map[string]any{"listeners": []any{
				map[string]any{"traffic_direction": "OUTBOUND", "filter_chains": []any{map[string]any{"filters": []any{map[string]any{"name": "envoy.filters.network.tcp_proxy", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy", "cluster": "BlackHoleCluster"}}}}}},
				map[string]any{"traffic_direction": direction, "filter_chains": []any{map[string]any{"filters": []any{map[string]any{"name": "envoy.filters.network.http_connection_manager", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager", "http_filters": []any{map[string]any{"name": "envoy.filters.http.router"}}}}}}}},
			}, "cluster": map[string]any{"name": "BlackHoleCluster", "type": "STATIC"}}
			raw, _ := json.Marshal(root)
			if qualification.ValidEgressContainment(raw) {
				t.Fatal("an extra ungoverned HTTP listener acquired forwarding authority")
			}
		})
	}
}

func TestNativeUDPAndUnknownListenerExtensionsCannotBypassHTTP(t *testing.T) {
	for _, listener := range []string{
		`{"name":"udp-tunnel","address":{"socket_address":{"protocol":"UDP","port_value":19000}},"udp_listener_config":{},"listener_filters":[{"name":"envoy.filters.udp_listener.udp_proxy"}]}`,
		`{"name":"hidden-tunnel","listener_filters":[{"name":"custom.forwarder","typed_config":{"@type":"custom.Forwarder"}}]}`,
	} {
		raw := []byte(`{"cluster":{"name":"BlackHoleCluster","type":"STATIC"},"listeners":[{"traffic_direction":"OUTBOUND","filter_chains":[{"filters":[{"name":"envoy.filters.network.tcp_proxy","typed_config":{"@type":"type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy","cluster":"BlackHoleCluster"}}]}]},` + listener + `]}`)
		if qualification.ValidEgressContainment(raw) {
			t.Fatal("unqualified UDP/listener extension gained proxy-owned egress")
		}
	}
}

func TestProtectedHTTPManagerCannotBeDisabledOrExtended(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any, map[string]any, map[string]any)
		want   bool
	}{
		{"protected manager", func(_, _, _ map[string]any) {}, true},
		{"disabled Go", func(_, goFilter, _ map[string]any) { goFilter["disabled"] = true }, false},
		{"route override", func(root, _, _ map[string]any) {
			root["route_config"] = map[string]any{"virtual_hosts": []any{map[string]any{"typed_per_filter_config": map[string]any{"envoy.filters.http.golang": map[string]any{"@type": "type.googleapis.com/envoy.config.route.v3.FilterConfig", "disabled": true}}}}}
		}, false},
		{"upstream router extension", func(_, _, cfg map[string]any) {
			filters := cfg["http_filters"].([]any)
			router := filters[len(filters)-1].(map[string]any)["typed_config"].(map[string]any)
			router["upstream_http_filters"] = []any{map[string]any{"name": "unqualified.lua"}}
		}, false},
		{"wrapped cluster HTTP extension", func(root, _, _ map[string]any) {
			root["upstream_options"] = map[string]any{"@type": "type.googleapis.com/udpa.type.v1.TypedStruct", "type_url": "type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions", "value": map[string]any{"http_filters": []any{map[string]any{"name": "unqualified.lua"}}}}
		}, false},
		{"cluster HTTP extension", func(root, _, _ map[string]any) {
			root["upstream_options"] = map[string]any{"@type": "type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions", "http_filters": []any{map[string]any{"name": "unqualified.lua"}}}
		}, false},
		{"unqualified ECDS alias", func(root, _, cfg map[string]any) {
			name := "binding-traceparent.extra"
			root["extensions"] = []any{map[string]any{"ecds_filter": map[string]any{"name": name, "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua", "inline_code": "function envoy_on_request(h) h:httpCall('upstream',{},'',1) end"}}}}
			cfg["http_filters"] = append([]any{map[string]any{"name": name, "config_discovery": map[string]any{}}}, cfg["http_filters"].([]any)...)
		}, false},
		{"pre-Go Lua", func(_, _, cfg map[string]any) {
			filters := cfg["http_filters"].([]any)
			cfg["http_filters"] = append([]any{map[string]any{"name": "unqualified.lua", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua", "inline_code": "function envoy_on_request(h) h:httpCall('upstream', {}, '', 1) end"}}}, filters...)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			goFilter := map[string]any{"name": "envoy.filters.http.golang", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config", "plugin_config": map[string]any{"value": `{"direction":"outbound","local_workload_binding":true}`}}}
			cfg := map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager", "http_filters": []any{goFilter, map[string]any{"name": "envoy.filters.http.router", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"}}}}
			root := map[string]any{"cluster": map[string]any{"name": "BlackHoleCluster", "type": "STATIC"}, "listeners": []any{
				map[string]any{"traffic_direction": "OUTBOUND", "filter_chains": []any{map[string]any{"filters": []any{map[string]any{"name": "envoy.filters.network.tcp_proxy", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy", "cluster": "BlackHoleCluster"}}}}}},
				map[string]any{"traffic_direction": "OUTBOUND", "filter_chains": []any{map[string]any{"filters": []any{map[string]any{"name": "envoy.filters.network.http_connection_manager", "typed_config": cfg}}}}},
			}}
			tc.mutate(root, goFilter, cfg)
			raw, _ := json.Marshal(root)
			if got := qualification.ValidEgressContainment(raw, "binding"); got != tc.want {
				t.Fatalf("qualification=%v wanted %v", got, tc.want)
			}
		})
	}
}

func TestPinnedLocalMetricsListenerRequiresExactLocalRoute(t *testing.T) {
	for _, tc := range []struct {
		name, ip    string
		extraRouter bool
		compression string
		want        bool
	}{{name: "local stats", ip: "127.0.0.1", want: true}, {name: "remote stats", ip: "192.0.2.1"}, {name: "upstream processing", ip: "127.0.0.1", extraRouter: true}, {name: "pinned response compression", ip: "127.0.0.1", compression: "pinned", want: true}, {name: "request compression injection", ip: "127.0.0.1", compression: "request"}, {name: "unqualified compression library", ip: "127.0.0.1", compression: "unknown"}} {
		t.Run(tc.name, func(t *testing.T) {
			router := map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"}
			if tc.extraRouter {
				router["upstream_http_filters"] = []any{map[string]any{"name": "unqualified"}}
			}
			root := map[string]any{"clusters": []any{map[string]any{"name": "BlackHoleCluster", "type": "STATIC"}, map[string]any{"name": "prometheus_stats", "type": "STATIC", "load_assignment": map[string]any{"endpoints": []any{map[string]any{"lb_endpoints": []any{map[string]any{"endpoint": map[string]any{"address": map[string]any{"socket_address": map[string]any{"address": tc.ip, "port_value": 15000}}}}}}}}}}, "listeners": []any{
				map[string]any{"traffic_direction": "OUTBOUND", "filter_chains": []any{map[string]any{"filters": []any{map[string]any{"name": "envoy.filters.network.tcp_proxy", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy", "cluster": "BlackHoleCluster"}}}}}},
				map[string]any{"address": map[string]any{"socket_address": map[string]any{"address": "0.0.0.0", "port_value": 15090}}, "filter_chains": []any{map[string]any{"filters": []any{map[string]any{"name": "envoy.filters.network.http_connection_manager", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager", "http_filters": []any{map[string]any{"name": "envoy.filters.http.router", "typed_config": router}}, "route_config": map[string]any{"virtual_hosts": []any{map[string]any{"routes": []any{map[string]any{"match": map[string]any{"prefix": "/stats/prometheus"}, "route": map[string]any{"cluster": "prometheus_stats"}}}}}}}}}}}},
			}}
			if tc.compression != "" {
				var add func(any)
				add = func(value any) {
					switch v := value.(type) {
					case []any:
						for _, x := range v {
							add(x)
						}
					case map[string]any:
						if v["@type"] == "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager" {
							compressed := []any{}
							for _, alg := range []struct{ name, typ string }{{"brotli", "Brotli"}, {"zstd", "Zstd"}, {"gzip", "Gzip"}} {
								cfg := map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.http.compressor.v3.Compressor", "compressor_library": map[string]any{"name": "stats_" + alg.name, "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.compression." + alg.name + ".compressor.v3." + alg.typ}}, "response_direction_config": map[string]any{"common_config": map[string]any{"content_type": []any{"text/plain", "application/vnd.google.protobuf", "application/openmetrics-text", "application/openmetrics-protobuf"}}}}
								if tc.compression == "request" {
									cfg["request_direction_config"] = map[string]any{}
								}
								if tc.compression == "unknown" {
									cfg["compressor_library"].(map[string]any)["typed_config"] = map[string]any{"@type": "type.googleapis.com/envoy.extensions.compression.unqualified"}
								}
								compressed = append(compressed, map[string]any{"name": "envoy.filters.http.compressor." + alg.name, "typed_config": cfg})
							}
							v["http_filters"] = append(compressed, v["http_filters"].([]any)...)
							return
						}
						for _, x := range v {
							add(x)
						}
					}
				}
				add(root)
			}
			raw, _ := json.Marshal(root)
			if got := qualification.ValidEgressContainment(raw, "binding"); got != tc.want {
				t.Fatalf("qualification=%v wanted %v", got, tc.want)
			}
		})
	}
}

func TestPinnedNativeTCPStatsCannotBeReplacedWithWasm(t *testing.T) {
	for _, tc := range []struct {
		typ  string
		want bool
	}{{"type.googleapis.com/stats.PluginConfig", true}, {"type.googleapis.com/envoy.extensions.filters.network.wasm.v3.Wasm", false}} {
		raw := []byte(`{"cluster":{"name":"BlackHoleCluster","type":"STATIC"},"listeners":[{"traffic_direction":"OUTBOUND","filter_chains":[{"filters":[{"name":"istio.stats","typed_config":{"@type":"` + tc.typ + `"}},{"name":"envoy.filters.network.tcp_proxy","typed_config":{"@type":"type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy","cluster":"BlackHoleCluster"}}]}]}]}`)
		if got := qualification.ValidEgressContainment(raw); got != tc.want {
			t.Fatalf("type %s qualification=%v want %v", tc.typ, got, tc.want)
		}
	}
}

func TestNativeRBACOnlyQualifiesBeforeExactBlackHole(t *testing.T) {
	for _, tc := range []struct {
		name, cluster, typ string
		alternate          bool
		want               bool
	}{
		{"native deny path", "BlackHoleCluster", "type.googleapis.com/envoy.extensions.filters.network.rbac.v3.RBAC", false, true},
		{"forwarding path", "PassthroughCluster", "type.googleapis.com/envoy.extensions.filters.network.rbac.v3.RBAC", false, false},
		{"other extension", "BlackHoleCluster", "custom.Forwarder", false, false},
		{"alternate extension", "BlackHoleCluster", "type.googleapis.com/envoy.extensions.filters.network.rbac.v3.RBAC", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rbac := map[string]any{"name": "envoy.filters.network.rbac", "typed_config": map[string]any{"@type": tc.typ, "rules": map[string]any{"policies": map[string]any{}}, "stat_prefix": "tcp.", "shadow_rules_stat_prefix": "istio_dry_run_allow_"}}
			if tc.alternate {
				rbac["config_discovery"] = map[string]any{}
			}
			root := map[string]any{"cluster": map[string]any{"name": "BlackHoleCluster", "type": "STATIC"}, "listeners": []any{map[string]any{"traffic_direction": "OUTBOUND", "filter_chains": []any{map[string]any{"filters": []any{rbac, map[string]any{"name": "envoy.filters.network.tcp_proxy", "typed_config": map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy", "cluster": tc.cluster}}}}}}}}
			raw, _ := json.Marshal(root)
			if got := qualification.ValidEgressContainment(raw); got != tc.want {
				t.Fatalf("qualified=%v want %v", got, tc.want)
			}
		})
	}
}
