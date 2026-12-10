// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

// ValidFilterChainsForRuntime qualifies the response profile selected by the
// actual proxy runtime, independently of the operator process environment.
func ValidFilterChainsForRuntime(raw []byte, binding string, inboundTLS bool, responseSettings ...string) bool {
	responseEnabled := false
	for _, setting := range responseSettings {
		if setting == "" {
			continue
		}
		enabled, err := strconv.ParseBool(setting)
		if err != nil {
			return false
		}
		responseEnabled = responseEnabled || enabled
	}
	return validFilterChains(raw, binding, inboundTLS, responseEnabled)
}

// ValidFilterChains conservatively requires informational suppression when no
// generation-bound runtime setting is supplied by the caller.
func ValidFilterChains(raw []byte, binding string, inboundTLS ...bool) bool {
	return validFilterChains(raw, binding, len(inboundTLS) == 0 || inboundTLS[0], true)
}

func validFilterChains(raw []byte, binding string, inboundTLS, responseEnabled bool) bool {
	var root interface{}
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	directions := map[string]bool{}
	loadedWasm := activeTraceparentExtensions(root, binding)

	valid := true
	var walk func(interface{})
	walk = func(value interface{}) {
		switch v := value.(type) {
		case map[string]interface{}:
			if v["@type"] == "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext" {
				stateless, _ := v["disable_stateless_session_resumption"].(bool)
				stateful, _ := v["disable_stateful_session_resumption"].(bool)
				// Accept both Envoy protobuf JSON naming conventions.
				if v["disableStatelessSessionResumption"] == true {
					stateless = true
				}
				if v["disableStatefulSessionResumption"] == true {
					stateful = true
				}
				if inboundTLS && (!stateless || !stateful) {
					valid = false
				}
			}

			denyOnlyTLS := tlsBlackholeOnly(v)
			for key, child := range v {
				if denyOnlyTLS && (key == "transport_socket" || key == "transportSocket") {
					continue
				}
				if key == "warming_state" || key == "warmingState" || key == "draining_state" || key == "drainingState" || key == "error_state" || key == "errorState" {
					continue
				}
				if key == "http_filters" || key == "httpFilters" {
					filters, ok := child.([]interface{})
					if !ok {
						valid = false
						continue
					}
					goIndex, wasmIndex, bridgeIndex, routerIndex := -1, -1, -1, -1
					localIndex := -1
					localRequired := false
					for i, item := range filters {
						filter, ok := item.(map[string]interface{})
						if !ok {
							continue
						}
						name, _ := filter["name"].(string)
						if name == "ioc.local_origin" {
							typed, _ := filter["typed_config"].(map[string]interface{})
							if typed == nil {
								typed, _ = filter["typedConfig"].(map[string]interface{})
							}
							code, _ := typed["inline_code"].(string)
							if code == "" {
								code, _ = typed["inlineCode"].(string)
							}
							if typed["@type"] == "type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua" && code == contract.LocalOriginLua {
								localIndex = i
							}
						}
						if name == "envoy.filters.http.router" {
							routerIndex = i
						}
						if traceparentFilterName(name, binding) {
							if (wasmFileLoaded(filter) && wasmPreservesContext(filter)) || loadedWasm[name] {
								wasmIndex = i
							}
						}
						if name == "ioc.active_span_bridge" && ValidActiveSpanBridge(filter) {
							bridgeIndex = i
						}
						if name == "envoy.filters.http.golang" {
							encoded, _ := json.Marshal(filter)
							text := string(encoded)
							if !strings.Contains(text, "ioc_sidecar_core.so") || !strings.Contains(text, "ioc_sidecar_core") || !strings.Contains(text, "/etc/sidecar/profile/sidecar-spec.yaml") {
								valid = false
							}
							goIndex = i
							typed, _ := filter["typed_config"].(map[string]interface{})
							if typed == nil {
								typed, _ = filter["typedConfig"].(map[string]interface{})
							}
							plugin, _ := typed["plugin_config"].(map[string]interface{})
							if plugin == nil {
								plugin, _ = typed["pluginConfig"].(map[string]interface{})
							}
							value, _ := plugin["value"].(string)
							var reference struct {
								LocalWorkloadBinding bool   `json:"local_workload_binding"`
								SpecPath             string `json:"spec_path"`
								Direction            string `json:"direction"`
								ActiveSpanBridge     bool   `json:"active_span_bridge"`
							}
							if json.Unmarshal([]byte(value), &reference) != nil || reference.SpecPath != "/etc/sidecar/profile/sidecar-spec.yaml" || !reference.ActiveSpanBridge || (reference.Direction != "inbound" && reference.Direction != "outbound") {
								valid = false
							} else {
								directions[reference.Direction] = true
								localRequired = reference.LocalWorkloadBinding
								if localRequired != (reference.Direction == "outbound") {
									valid = false
								}
							}
						}
					}
					if goIndex >= 0 {
						// The Go filter's encode1xxHeaders callback does not enter Go.
						// Omitted is Envoy's false default (admin dumps omit it).
						// Check both protobuf JSON spellings, even when both occur.
						for _, key := range []string{"proxy_100_continue", "proxy100Continue"} {
							if value, present := v[key]; responseEnabled && present && value != false {
								valid = false
							}
						}
						if localRequired && (localIndex < 0 || localIndex >= goIndex) {
							valid = false
						}
						if wasmIndex < 0 || bridgeIndex < 0 || routerIndex < 0 || !(wasmIndex < bridgeIndex && bridgeIndex < goIndex && goIndex < routerIndex) {
							valid = false
						}
					}
				}
				walk(child)
			}
		case []interface{}:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(root)
	return directions["inbound"] && directions["outbound"] && valid
}

func traceparentFilterName(name, binding string) bool {
	name = name[strings.LastIndex(name, "/")+1:]
	name = strings.SplitN(name, "~", 2)[0]
	return name == binding+"-traceparent" || strings.HasPrefix(name, binding+"-traceparent.") || strings.HasSuffix(name, "."+binding+"-traceparent")
}

func wasmFileLoaded(filter map[string]interface{}) bool {
	for _, path := range [][]string{{"typed_config", "config", "vm_config", "code", "local", "filename"}, {"typedConfig", "config", "vmConfig", "code", "local", "filename"}} {
		filename, _, _ := unstructured.NestedString(filter, path...)
		if filename == "/etc/sidecar/wasm/ioc_traceparent.wasm" {
			return true
		}
	}
	return false
}

// ECDS can retain the requested extension config after on_configure rejects it,
// without exposing error_state or version_info. Runtime evidence must accompany
// the structural dump: a live VM, this binding's plugin instance, and the
// traceparent metric defined only after its configuration is accepted.
func RuntimeReadiness(raw []byte, binding string) (bool, bool) {
	var result struct {
		Stats []struct {
			Name  string  `json:"name"`
			Value float64 `json:"value"`
		} `json:"stats"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return false, false
	}
	active, plugin, configured := false, false, false
	auditCFNFound, auditCFN := false, true
	for _, stat := range result.Stats {
		if strings.HasPrefix(stat.Name, "wasm.envoy.wasm.runtime.") && strings.HasSuffix(stat.Name, ".active") && stat.Value > 0 {
			active = true
		}
		if strings.HasPrefix(stat.Name, "wasm.") && strings.HasSuffix(stat.Name, ".vm_reload") && stat.Value >= 0 {
			name := strings.TrimSuffix(strings.TrimPrefix(stat.Name, "wasm."), ".vm_reload")
			if traceparentFilterName(name, binding) {
				plugin = true
			}
		}
		if (stat.Name == "wasmcustom.ioc_traceparent.injected" || stat.Name == "ioc_traceparent.injected") && stat.Value >= 0 {
			configured = true
		}
		if strings.HasSuffix(stat.Name, "ioc.audit_cfn_reachable") {
			auditCFNFound = true
			if stat.Value != 1 {
				auditCFN = false
			}
		}
	}
	return active && plugin && configured, auditCFNFound && auditCFN
}

func wasmPreservesContext(filter map[string]interface{}) bool {
	for _, path := range [][]string{{"typed_config", "config", "configuration", "value"}, {"typedConfig", "config", "configuration", "value"}} {
		value, _, _ := unstructured.NestedString(filter, path...)
		if value == "preserve" {
			return true
		}
		var mode map[string]interface{}
		if json.Unmarshal([]byte(value), &mode) == nil && len(mode) == 1 && mode["mode"] == "preserve" {
			return true
		}
	}
	return false
}

func ValidActiveSpanBridge(filter map[string]interface{}) bool {
	raw, _ := json.Marshal(filter)
	var config struct {
		Typed struct {
			Type      string `json:"@type"`
			Mutations struct {
				Request []struct {
					Append struct {
						Header    struct{ Key, Value string }
						Action    string `json:"append_action"`
						KeepEmpty bool   `json:"keep_empty_value"`
					} `json:"append"`
				} `json:"request_mutations"`
			} `json:"mutations"`
		} `json:"typed_config"`
	}
	if json.Unmarshal(raw, &config) != nil || config.Typed.Type != "type.googleapis.com/envoy.extensions.filters.http.header_mutation.v3.HeaderMutation" || len(config.Typed.Mutations.Request) != 2 {
		return false
	}
	expected := map[string]string{"x-ioc-active-trace-id": "%TRACE_ID%", "x-ioc-active-span-id": "%SPAN_ID%"}
	for _, mutation := range config.Typed.Mutations.Request {
		append := mutation.Append
		if expected[append.Header.Key] != append.Header.Value || append.Header.Value == "" || append.Action != "OVERWRITE_IF_EXISTS_OR_ADD" || !append.KeepEmpty {
			return false
		}
		delete(expected, append.Header.Key)
	}
	return len(expected) == 0
}

// A ready proxy must load the immutable generation gate in every active Go
// direction. Warming or draining configurations are not installation receipts.
func ValidRuntimeGateDump(raw []byte, expected runtimegate.KubernetesConfig, profileSHA ...string) bool {
	var root interface{}
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	directions := map[string]bool{}
	valid := true
	var walk func(interface{}, string)
	walk = func(value interface{}, path string) {
		switch node := value.(type) {
		case map[string]interface{}:
			if node["name"] == "envoy.filters.http.golang" {
				typed, _ := node["typed_config"].(map[string]interface{})
				if typed == nil {
					typed, _ = node["typedConfig"].(map[string]interface{})
				}
				plugin, _ := typed["plugin_config"].(map[string]interface{})
				if plugin == nil {
					plugin, _ = typed["pluginConfig"].(map[string]interface{})
				}
				text, _ := plugin["value"].(string)
				reference, err := envoy.ParsePluginReference([]byte(text))
				if err != nil || reference.ActivationKubernetes == nil || !reflect.DeepEqual(*reference.ActivationKubernetes, expected) || (len(profileSHA) > 0 && reference.SpecSHA256 != profileSHA[0]) {
					valid = false
				} else {
					directions[reference.Direction] = true
				}
			}
			for key, child := range node {
				// Bootstrap node.extensions describes binary capabilities. Its
				// named entries are not installed HTTP filter configurations.
				if key == "extensions" && strings.HasSuffix(path, "/bootstrap/node") {
					continue
				}
				if key == "warming_state" || key == "warmingState" || key == "draining_state" || key == "drainingState" || key == "error_state" || key == "errorState" {
					continue
				}
				walk(child, path+"/"+key)
			}
		case []interface{}:
			for _, child := range node {
				walk(child, path)
			}
		}
	}
	walk(root, "")
	return valid && directions["inbound"] && directions["outbound"]
}

// An opaque chain terminating only in BlackHoleCluster never admits an HTTP
// request or reaches the certificate-bound CF gate. Its existing TLS context
// must be retained: adding a context to raw TLS passthrough breaks Istio LDS.
// Full listener/cluster containment is checked independently before release.
func tlsBlackholeOnly(chain map[string]interface{}) bool {
	filters := arr(chain, "filters")
	if len(filters) == 0 {
		return false
	}
	terminal, ok := filters[len(filters)-1].(map[string]any)
	if !ok || terminal["name"] != "envoy.filters.network.tcp_proxy" {
		return false
	}
	for i, item := range filters {
		f, ok := item.(map[string]interface{})
		if !ok {
			return false
		}
		cfg := obj(f, "typed_config", "typedConfig")
		switch f["name"] {
		case "envoy.filters.network.tcp_proxy":
			if i != len(filters)-1 || cfg["@type"] != "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy" || cfg["cluster"] != "BlackHoleCluster" {
				return false
			}
			for key := range cfg {
				switch key {
				case "@type", "cluster", "stat_prefix", "statPrefix":
				default:
					return false
				}
			}
		case "envoy.filters.network.rbac":
			if i == len(filters)-1 || !safeBlackholeRBAC(f) {
				return false
			}
		case "istio.metadata_exchange":
			if i == len(filters)-1 || nativeConfigType(cfg) != "type.googleapis.com/envoy.tcp.metadataexchange.config.MetadataExchange" {
				return false
			}
		case "istio.stats":
			if i == len(filters)-1 || nativeConfigType(cfg) != "type.googleapis.com/stats.PluginConfig" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Native RBAC only narrows a chain already proven to terminate in the empty
// BlackHoleCluster. ECDS, alternate configs and extension matchers are excluded.
func safeBlackholeRBAC(filter map[string]any) bool {
	for key := range filter {
		if key != "name" && key != "typed_config" && key != "typedConfig" {
			return false
		}
	}
	cfg := obj(filter, "typed_config", "typedConfig")
	if cfg["@type"] != "type.googleapis.com/envoy.extensions.filters.network.rbac.v3.RBAC" {
		return false
	}
	for key := range cfg {
		switch key {
		case "@type", "rules", "shadow_rules", "shadowRules", "stat_prefix", "statPrefix", "shadow_rules_stat_prefix", "shadowRulesStatPrefix":
		default:
			return false
		}
	}
	var nativeOnly func(any) bool
	nativeOnly = func(value any) bool {
		switch node := value.(type) {
		case map[string]any:
			for key, child := range node {
				if key == "@type" || key == "typed_config" || key == "typedConfig" || key == "audit_logging_options" || key == "auditLoggingOptions" {
					return false
				}
				if !nativeOnly(child) {
					return false
				}
			}
		case []any:
			for _, child := range node {
				if !nativeOnly(child) {
					return false
				}
			}
		}
		return true
	}
	for _, key := range []string{"rules", "shadow_rules", "shadowRules"} {
		if !nativeOnly(cfg[key]) {
			return false
		}
	}
	return true
}
