// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"reflect"
	"sigs.k8s.io/yaml"
)

// PodProbe runs only fixed read-only pilot-agent admin requests in istio-proxy.
// It never uses workload-supplied commands, URL parameters or identity headers.
type PodProbe struct {
	Config *rest.Config
	Client kubernetes.Interface
}

func (p PodProbe) Check(ctx context.Context, pod corev1.Pod, release Release) (bool, bool, error) {
	binding := pod.Labels[ownerLabel]
	if binding == "" {
		return false, false, fmt.Errorf("missing binding")
	}
	imageOK := false
	for _, c := range pod.Spec.Containers {
		if c.Name == "istio-proxy" && c.Image == release.ProxyImage {
			imageOK = true
		}
	}
	if !imageOK {
		return false, false, fmt.Errorf("unexpected injected proxy artifact")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	dump, err := p.admin(ctx, pod, "config_dump")
	if err != nil {
		return false, false, err
	}
	profile, err := p.Client.CoreV1().ConfigMaps(pod.Namespace).Get(ctx, binding+"-profile", metav1.GetOptions{})
	if err != nil {
		return false, false, fmt.Errorf("protected profile is unavailable")
	}
	var spec envoy.SidecarSpec
	if yaml.UnmarshalStrict([]byte(profile.Data["sidecar-spec.yaml"]), &spec) != nil || spec.Mediation == nil {
		return false, false, fmt.Errorf("protected profile is invalid")
	}
	if expected := profile.Data["mcp-loopback.json"]; expected != "" {
		var integration mcpLoopback
		if json.Unmarshal([]byte(expected), &integration) != nil || !validMCPLoopbackDump(dump, integration) {
			return false, false, fmt.Errorf("MCP loopback upstream is not installed")
		}
	}
	if expected := profile.Data["activation-kubernetes.json"]; expected != "" {
		var activation runtimegate.KubernetesConfig
		if json.Unmarshal([]byte(expected), &activation) != nil || !validRuntimeGateDump(dump, activation, hash([]byte(profile.Data["sidecar-spec.yaml"]))) {
			return false, false, fmt.Errorf("active filter generation gate differs from the protected binding")
		}
	}
	if !validFilterChains(dump, binding, requiresInboundTLS(spec)) {
		return false, false, fmt.Errorf("required active filter chain is missing or out of order")
	}
	stats, err := p.admin(ctx, pod, "stats?format=json&filter=ioc.audit_journal_reachable|wasm")
	if err != nil {
		return false, false, err
	}
	proxy, journal := runtimeReadiness(stats, binding)
	return proxy, journal, nil
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(raw []byte) (int, error) {
	if len(raw) > b.limit-b.Len() {
		return 0, fmt.Errorf("proxy admin response exceeds limit")
	}
	return b.Buffer.Write(raw)
}
func (p PodProbe) admin(ctx context.Context, pod corev1.Pod, path string) ([]byte, error) {
	request := p.Client.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("exec").VersionedParams(&corev1.PodExecOptions{Container: "istio-proxy", Command: []string{"/usr/local/bin/pilot-agent", "request", "GET", path}, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(p.Config, "POST", request.URL())
	if err != nil {
		return nil, err
	}
	output := &boundedBuffer{limit: 8 * 1024 * 1024}
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: output, Stderr: io.Discard})
	if err != nil {
		return nil, fmt.Errorf("proxy admin probe failed")
	}
	return output.Bytes(), nil
}

func validFilterChains(raw []byte, binding string, inboundTLS ...bool) bool {
	var root interface{}
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	directions := map[string]bool{}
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
					if typed["@type"] == "type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm" && traceparentFilterName(name, binding) && wasmFileLoaded(filter) && wasmPreservesContext(filter) {
						loadedWasm[name] = true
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
				if (len(inboundTLS) == 0 || inboundTLS[0]) && (!stateless || !stateful) {
					valid = false
				}
			}

			for key, child := range v {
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
							if typed["@type"] == "type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua" && code == localOriginLua {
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
						if name == "ioc.active_span_bridge" && validActiveSpanBridge(filter) {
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
func runtimeReadiness(raw []byte, binding string) (bool, bool) {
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
	journalFound, journal := false, true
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
		if strings.HasSuffix(stat.Name, "ioc.audit_journal_reachable") {
			journalFound = true
			if stat.Value != 1 {
				journal = false
			}
		}
	}
	return active && plugin && configured, journalFound && journal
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

func validActiveSpanBridge(filter map[string]interface{}) bool {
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
func validRuntimeGateDump(raw []byte, expected runtimegate.KubernetesConfig, profileSHA ...string) bool {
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
