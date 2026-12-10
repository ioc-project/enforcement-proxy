// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package install_test

import (
	"encoding/json"
	"fmt"
	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestSharedProxyConfigPreservesLaterForeignChanges(t *testing.T) {
	_, _, dep := optest.Fixture(t)
	binding := kube.BindingName("mas", "agent")
	values := optest.RuntimeValues()
	values["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	if err := install.PatchTemplate(dep, binding, "hash", binding+"-profile", optest.Release(), values); err != nil {
		t.Fatal(err)
	}
	var config map[string]interface{}
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations["proxy.istio.io/config"]), &config)
	config["holdApplicationUntilProxyStarts"] = true
	config["proxyMetadata"].(map[string]interface{})["FOREIGN_LATER"] = "keep"
	raw, _ := json.Marshal(config)
	dep.Spec.Template.Annotations["proxy.istio.io/config"] = string(raw)
	delete(values, "ENFORCEMENT_FAILURE_POSTURE")
	if err := install.PatchTemplate(dep, binding, "new-hash", binding+"-profile", optest.Release(), values); err != nil {
		t.Fatal(err)
	}
	if err := install.RemoveTemplate(dep, binding); err != nil {
		t.Fatal(err)
	}
	config = nil
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations["proxy.istio.io/config"]), &config)
	if config["holdApplicationUntilProxyStarts"] != true {
		t.Fatal("foreign proxy option lost")
	}
	metadata := config["proxyMetadata"].(map[string]interface{})
	if len(metadata) != 1 || metadata["FOREIGN_LATER"] != "keep" {
		t.Fatalf("owned runtime leaked after de-adoption: %v", metadata)
	}
}

func TestRemovedRuntimeOptionCannotSurviveInProxyAnnotation(t *testing.T) {
	_, _, dep := optest.Fixture(t)
	binding := kube.BindingName("mas", "agent")
	values := optest.RuntimeValues()
	values["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	if err := install.PatchTemplate(dep, binding, "hash", binding+"-profile", optest.Release(), values); err != nil {
		t.Fatal(err)
	}
	delete(values, "ENFORCEMENT_FAILURE_POSTURE")
	if err := install.PatchTemplate(dep, binding, "new-hash", binding+"-profile", optest.Release(), values); err != nil {
		t.Fatal(err)
	}
	var config struct {
		Metadata map[string]string `json:"proxyMetadata"`
	}
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations["proxy.istio.io/config"]), &config)
	if _, exists := config.Metadata["ENFORCEMENT_FAILURE_POSTURE"]; exists {
		t.Fatal("removed fail_open runtime option still overrides the default posture")
	}
}

func TestSupportedIstioNamedAnnotationsPreserveForeignEntries(t *testing.T) {
	_, _, dep := optest.Fixture(t)
	dep.Spec.Template.Annotations[contract.UserVolume] = `{"foreign":{"emptyDir":{}}}`
	dep.Spec.Template.Annotations[contract.UserMount] = `{"foreign":{"mountPath":"/foreign","readOnly":true}}`
	binding := kube.BindingName("mas", "agent")
	if err := install.PatchTemplate(dep, binding, "hash", binding+"-profile", optest.Release(), optest.RuntimeValues()); err != nil {
		t.Fatal(err)
	}
	var values map[string]map[string]interface{}
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[contract.UserMount]), &values); err != nil {
		t.Fatalf("unsupported injection annotation: %v", err)
	}
	values["later"] = map[string]interface{}{"mountPath": "/later"}
	raw, _ := json.Marshal(values)
	dep.Spec.Template.Annotations[contract.UserMount] = string(raw)
	if err := install.PatchTemplate(dep, binding, "new-hash", binding+"-profile", optest.Release(), optest.RuntimeValues()); err != nil {
		t.Fatal(err)
	}
	if err := install.RemoveTemplate(dep, binding); err != nil {
		t.Fatal(err)
	}
	values = nil
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[contract.UserMount]), &values); err != nil {
		t.Fatal(err)
	}
	if len(values) != 2 || values["foreign"]["mountPath"] != "/foreign" || values["later"]["mountPath"] != "/later" {
		t.Fatalf("foreign annotations changed: %v", values)
	}
}

func TestOperatorUsesActiveSpanBridgeAndPreservesOriginalCarrier(t *testing.T) {
	objects := install.DesiredResources("team", "binding", nil, common.Config{Release: optest.Release(), TelemetryProvider: "otel"})
	for _, object := range objects {
		raw, _ := json.Marshal(object.Object)
		if object.GetKind() == "EnvoyFilter" {
			text := string(raw)
			for _, want := range []string{"envoy.extensions.filters.http.header_mutation", "%TRACE_ID%", "%SPAN_ID%", "OVERWRITE_IF_EXISTS_OR_ADD", `active_span_bridge\":true`} {
				if !strings.Contains(text, want) {
					t.Fatalf("missing %s: %s", want, text)
				}
			}
			if strings.Contains(text, "traceparent\"") {
				t.Fatalf("bridge fabricates transport carrier: %s", text)
			}
		}
		if object.GetKind() == "WasmPlugin" && !strings.Contains(string(raw), `"pluginConfig":{"mode":"preserve"}`) {
			t.Fatalf("Wasm still invents independent trace: %s", raw)
		}
	}
}

func TestQualificationRejectsIndependentWasmTraceWithoutActiveSpanBridge(t *testing.T) {
	wasm := map[string]interface{}{"name": "binding-traceparent.team", "typed_config": map[string]interface{}{"config": map[string]interface{}{"vm_config": map[string]interface{}{"code": map[string]interface{}{"local": map[string]interface{}{"filename": "/etc/sidecar/wasm/ioc_traceparent.wasm"}}}}}}
	goFilter := func(direction string) map[string]interface{} {
		return map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]interface{}{"value": `{"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"` + direction + `"}`}}}
	}
	raw, _ := json.Marshal(map[string]interface{}{"http_filters": []interface{}{wasm, goFilter("inbound"), goFilter("outbound"), map[string]interface{}{"name": "envoy.filters.http.router"}}})
	if qualification.ValidFilterChains(raw, "binding") {
		t.Fatal("old independent trace synthesis chain qualified")
	}
}

func TestBridgeQualificationRejectsSpoofableMutation(t *testing.T) {
	for _, kind := range []string{"append", "omit-empty-overwrite", "caller-value"} {
		filter := bridgeTestFilter()
		config := filter["typed_config"].(map[string]interface{})
		append := config["mutations"].(map[string]interface{})["request_mutations"].([]interface{})[0].(map[string]interface{})["append"].(map[string]interface{})
		switch kind {
		case "append":
			append["append_action"] = "APPEND_IF_EXISTS_OR_ADD"
		case "omit-empty-overwrite":
			delete(append, "keep_empty_value")
		case "caller-value":
			append["header"].(map[string]interface{})["value"] = "%REQ(x-ioc-active-trace-id)%"
		}
		if qualification.ValidActiveSpanBridge(filter) {
			t.Fatalf("spoofable %s mutation qualified", kind)
		}
	}
}

func TestQualificationRequiresOrderedLoadedFiltersAndObservesCFNReceipts(t *testing.T) {
	dump := func(filters []interface{}) []byte {
		raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{"http_filters": filters}}})
		return raw
	}
	wasm := map[string]interface{}{"name": "binding-traceparent.team", "typed_config": map[string]interface{}{"config": map[string]interface{}{"configuration": map[string]interface{}{"value": `{"mode":"preserve"}`}, "vm_config": map[string]interface{}{"code": map[string]interface{}{"local": map[string]interface{}{"filename": "/etc/sidecar/wasm/ioc_traceparent.wasm"}}}}}}
	goFilter := func(direction string) map[string]interface{} {
		return map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]interface{}{"value": `{"local_workload_binding":` + fmt.Sprint(direction == "outbound") + `,"active_span_bridge":true,"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"` + direction + `"}`}}}
	}
	router := map[string]interface{}{"name": "envoy.filters.http.router"}
	for _, tc := range []struct {
		name    string
		filters []interface{}
		valid   bool
	}{
		{"both directions", []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(), goFilter("inbound"), goFilter("outbound"), router}, true},
		{"missing native origin", []interface{}{wasm, bridgeTestFilter(), goFilter("inbound"), goFilter("outbound"), router}, false},
		{"one direction only", []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(), goFilter("inbound"), router}, false},
		{"wrong order", []interface{}{goFilter("inbound"), wasm, router}, false},
		{"no wasm", []interface{}{goFilter("inbound"), router}, false},
		{"no go", []interface{}{wasm, router}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := qualification.ValidFilterChains(dump(tc.filters), "binding"); got != tc.valid {
				t.Fatalf("qualified=%v", got)
			}
		})
	}
	for _, tc := range []struct {
		name                      string
		stateless, stateful, want bool
	}{{"fresh handshake", true, true, true}, {"tickets enabled", false, true, false}, {"stateful cache enabled", true, false, false}, {"both enabled", false, false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			tls := map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext", "require_client_certificate": true, "disable_stateless_session_resumption": tc.stateless, "disable_stateful_session_resumption": tc.stateful}
			raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{"filter_chains": []interface{}{map[string]interface{}{"transport_socket": map[string]interface{}{"typed_config": tls}, "http_filters": []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(), goFilter("inbound"), goFilter("outbound"), router}}}}}})
			if got := qualification.ValidFilterChains(raw, "binding"); got != tc.want {
				t.Fatalf("qualification=%v want %v", got, tc.want)
			}
			if tc.want {
				var existing map[string]interface{}
				_ = json.Unmarshal(raw, &existing)
				opaque := map[string]interface{}{"transport_socket": map[string]interface{}{"typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext"}}, "filters": []interface{}{map[string]interface{}{"name": "envoy.filters.network.tcp_proxy", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.network.tcp_proxy.v3.TcpProxy", "cluster": "BlackHoleCluster"}}}}
				opaque["filters"] = append([]interface{}{map[string]interface{}{"name": "envoy.filters.network.rbac", "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.network.rbac.v3.RBAC", "rules": map[string]interface{}{"policies": map[string]interface{}{}}, "stat_prefix": "tcp.", "shadow_rules_stat_prefix": "istio_dry_run_allow_"}}}, opaque["filters"].([]interface{})...)
				existing["configs"] = append(existing["configs"].([]interface{}), opaque)
				withOpaque, _ := json.Marshal(existing)
				if !qualification.ValidFilterChains(withOpaque, "binding") {
					t.Fatal("denied opaque TLS chain needs unrelated HTTP handshake flags")
				}
				opaque["filters"].([]interface{})[1].(map[string]interface{})["typed_config"].(map[string]interface{})["cluster"] = "PassthroughCluster"
				withForwarding, _ := json.Marshal(existing)
				if qualification.ValidFilterChains(withForwarding, "binding") {
					t.Fatal("forwarding opaque TLS chain gained exemption")
				}
			}
			if !qualification.ValidFilterChains(raw, "binding", false) {
				t.Fatal("outbound-only profile requires unrelated inbound TLS resumption settings")
			}
		})
	}
	if _, auditCFN := qualification.RuntimeReadiness([]byte(`{"stats":[{"name":"ioc.audit_cfn_reachable","value":0}]}`), "binding"); auditCFN {
		t.Fatal("unreachable CFN reported reachable")
	}
	if _, auditCFN := qualification.RuntimeReadiness([]byte(`{"stats":[{"name":"ioc.audit_cfn_reachable","value":1}]}`), "binding"); !auditCFN {
		t.Fatal("successful CFN delivery not recognized")
	}
	for _, key := range []string{"error_state", "errorState"} {
		rejected := map[string]interface{}{"http_filters": []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(), goFilter("inbound"), goFilter("outbound"), router}}
		raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{
			"active_state": map[string]interface{}{"listener": map[string]interface{}{"http_filters": []interface{}{router}}},
			key:            map[string]interface{}{"failed_configuration": rejected}}}})
		if qualification.ValidFilterChains(raw, "binding") {
			t.Fatalf("rejected listener %s falsely qualified", key)
		}
	}
}

func TestQualificationResolvesActiveIstioTrafficExtensionWasm(t *testing.T) {
	name := "extensions.istio.io/trafficextension/team.binding-traceparent~istio-translated-wasmplugin"
	wasm := map[string]interface{}{"name": name, "config_discovery": map[string]interface{}{"type_urls": []interface{}{"type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm"}}}
	chain := func(direction string) map[string]interface{} {
		return map[string]interface{}{"http_filters": []interface{}{wasm, bridgeTestFilter(), localOriginTestFilter(),
			map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]interface{}{"value": `{"local_workload_binding":` + fmt.Sprint(direction == "outbound") + `,"active_span_bridge":true,"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"` + direction + `"}`}}},
			map[string]interface{}{"name": "envoy.filters.http.router"}}}
	}
	for _, tc := range []struct {
		name, filename string
		loaded, want   bool
	}{
		{"loaded", "/etc/sidecar/wasm/ioc_traceparent.wasm", true, true},
		{"not loaded", "/etc/sidecar/wasm/ioc_traceparent.wasm", false, false},
		{"wrong artifact", "/foreign.wasm", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configs := []interface{}{chain("inbound"), chain("outbound")}
			if tc.loaded {
				configs = append(configs, map[string]interface{}{"ecds_filters": []interface{}{map[string]interface{}{"ecds_filter": map[string]interface{}{"name": name, "typed_config": map[string]interface{}{"@type": "type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm", "config": map[string]interface{}{"configuration": map[string]interface{}{"value": `{"mode":"preserve"}`}, "vm_config": map[string]interface{}{"code": map[string]interface{}{"local": map[string]interface{}{"filename": tc.filename}}}}}}}}})
			}
			raw, _ := json.Marshal(map[string]interface{}{"configs": configs})
			if got := qualification.ValidFilterChains(raw, "binding"); got != tc.want {
				t.Fatalf("qualified=%v, want %v", got, tc.want)
			}
		})
	}
}

func bridgeTestFilter() map[string]interface{} {
	return install.ActiveSpanBridgePatch("SIDECAR_INBOUND")["patch"].(map[string]interface{})["value"].(map[string]interface{})
}

func TestRuntimeReadinessRejectsConfiguredButUnloadedWasm(t *testing.T) {
	// The failed live ECDS dump contained the expected filename/mode without
	// error_state; it was indistinguishable from the recovered config dump.
	// Only the recovered VM exposed these runtime/plugin metrics. The injected
	// counter is defined after on_configure accepts preserve mode, even at zero.
	for _, tt := range []struct {
		name            string
		raw             string
		proxy, auditCFN bool
	}{
		{name: "rejected ECDS with only CFN stats", raw: `{"stats":[{"name":"ioc.audit_cfn_reachable","value":0}]}`},
		{name: "no active VM", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":0},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0},{"name":"ioc.audit_cfn_reachable","value":1}]}`, auditCFN: true},
		{name: "foreign plugin VM", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":4},{"name":"wasm.team.other-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0}]}`},
		{name: "configuration did not complete", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":4},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0}]}`},
		{name: "idle recovered preserve VM", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":4},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0},{"name":"ioc.audit_cfn_reachable","value":0}]}`, proxy: true},
		{name: "VM and acknowledged CFN", raw: `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":4},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0},{"name":"ioc.audit_cfn_reachable","value":1}]}`, proxy: true, auditCFN: true},
		{name: "malformed", raw: `invalid`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			proxy, auditCFN := qualification.RuntimeReadiness([]byte(tt.raw), "binding")
			if proxy != tt.proxy || auditCFN != tt.auditCFN {
				t.Fatalf("runtime readiness = (%v, %v); want (%v, %v)", proxy, auditCFN, tt.proxy, tt.auditCFN)
			}
		})
	}
}

func localOriginTestFilter() map[string]interface{} {
	return install.LocalOriginPatch("SIDECAR_OUTBOUND")["patch"].(map[string]interface{})["value"].(map[string]interface{})
}

func TestInboundRequiresFreshTLSCertificateValidation(t *testing.T) {
	resources := install.DesiredResources("team", "binding", optest.RuntimeValues(), common.Config{Release: optest.Release()})
	found := false
	for _, resource := range resources {
		if resource.GetName() != "binding-inbound" {
			continue
		}
		patches, _, _ := unstructured.NestedSlice(resource.Object, "spec", "configPatches")
		for _, value := range patches {
			patch := value.(map[string]interface{})
			if patch["applyTo"] != "FILTER_CHAIN" {
				continue
			}
			context, _, _ := unstructured.NestedString(patch, "match", "context")
			tlsProtocol, _, _ := unstructured.NestedString(patch, "match", "listener", "filterChain", "transportProtocol")
			tls, _, _ := unstructured.NestedMap(patch, "patch", "value", "transport_socket", "typed_config")
			applicationProtocols, _, _ := unstructured.NestedString(patch, "match", "listener", "filterChain", "applicationProtocols")
			if context == "SIDECAR_INBOUND" && applicationProtocols == "istio-http/1.0,istio-http/1.1,istio-h2" && tlsProtocol == "tls" && tls["@type"] == "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext" && tls["disable_stateless_session_resumption"] == true && tls["disable_stateful_session_resumption"] == true {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("mediated inbound TLS allows resumption without fresh client certificate validation")
	}
}

func TestOutboundOnlyProfilePreservesOpaqueInboundTLS(t *testing.T) {
	for _, object := range install.DesiredResources("team", "binding", optest.RuntimeValues(), common.Config{Release: optest.Release()}, false) {
		patches, _, _ := unstructured.NestedSlice(object.Object, "spec", "configPatches")
		for _, value := range patches {
			if value.(map[string]interface{})["applyTo"] == "FILTER_CHAIN" {
				t.Fatal("outbound-only profile changes inbound TLS")
			}
		}
	}
}

func TestCertificateBoundPortGetsFreshTLSWithoutALPN(t *testing.T) {
	spec := envoy.SidecarSpec{Mediation: &envoy.MediationSpec{Inbound: &envoy.DirectionSpec{ControlRoutes: []envoy.ControlRoute{{Method: "POST", Path: "/ask", UpstreamCluster: "inbound|8000||", SourceURISAN: "spiffe://cluster.local/ns/team/sa/noa"}}}}}
	resources := install.InboundTLSPortResources("team", "binding", spec)
	if len(resources) != 1 {
		t.Fatal("certificate-bound ingress port has no TLS patch")
	}
	patches, _, _ := unstructured.NestedSlice(resources[0].Object, "spec", "configPatches")
	if len(patches) != 1 {
		t.Fatal("expected one deduplicated port patch")
	}
	patch := patches[0].(map[string]interface{})
	port, _, _ := unstructured.NestedInt64(patch, "match", "listener", "filterChain", "destinationPort")
	_, found, _ := unstructured.NestedString(patch, "match", "listener", "filterChain", "applicationProtocols")
	tls, _, _ := unstructured.NestedMap(patch, "patch", "value", "transport_socket", "typed_config")
	if port != 8000 || found || tls["disable_stateless_session_resumption"] != true || tls["disable_stateful_session_resumption"] != true {
		t.Fatal("destination-specific TLS HCM can resume without peer validation")
	}
	spec.Mediation.Inbound.ControlRoutes[0].SourceURISAN = ""
	if len(install.InboundTLSPortResources("team", "binding", spec)) != 0 {
		t.Fatal("public-only port changed opaque TLS context")
	}
}

// Go encode1xxHeaders does not enter the response authorization callbacks.
func TestQualificationRejectsInformationalResponseForwarding(t *testing.T) {
	for _, direction := range []string{"inbound", "outbound"} {
		for _, key := range []string{"proxy_100_continue", "proxy100Continue"} {
			for _, value := range []any{true, "false", nil, false} {
				t.Run(fmt.Sprintf("%s/%s/%v", direction, key, value), func(t *testing.T) {
					chains := []any{}
					for _, current := range []string{"inbound", "outbound"} {
						chain := map[string]any{"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager", "http_filters": []any{
							map[string]any{"name": "binding-traceparent.team", "typed_config": map[string]any{"config": map[string]any{"configuration": map[string]any{"value": "preserve"}, "vm_config": map[string]any{"code": map[string]any{"local": map[string]any{"filename": "/etc/sidecar/wasm/ioc_traceparent.wasm"}}}}}},
							bridgeTestFilter(), localOriginTestFilter(),
							map[string]any{"name": "envoy.filters.http.golang", "typed_config": map[string]any{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]any{"value": fmt.Sprintf(`{"local_workload_binding":%t,"active_span_bridge":true,"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":%q}`, current == "outbound", current)}}},
							map[string]any{"name": "envoy.filters.http.router"},
						}}
						if current == direction {
							chain[key] = value
						}
						chains = append(chains, map[string]any{"active_state": map[string]any{"listener": map[string]any{"filter_chains": []any{map[string]any{"filters": []any{map[string]any{"name": "envoy.filters.network.http_connection_manager", "typed_config": chain}}}}}}})
					}
					raw, err := json.Marshal(map[string]any{"configs": chains})
					if err != nil {
						t.Fatal(err)
					}
					if got := qualification.ValidFilterChains(raw, "binding"); got != (value == false) {
						t.Fatalf("informational response configuration qualified=%v, value=%v", got, value)
					}
					for _, setting := range []string{"", "false", "0", "true", "1", "invalid"} {
						want := setting == "" || setting == "false" || setting == "0" || (setting == "true" || setting == "1") && value == false
						if got := qualification.ValidFilterChainsForRuntime(raw, "binding", true, setting); got != want {
							t.Fatalf("runtime response=%q qualification=%v want=%v, proxy flag=%v", setting, got, want, value)
						}
					}
				})
			}
		}
	}
}

func TestGeneratedHCMDisablesInformationalResponseForwarding(t *testing.T) {
	objects := install.DesiredResources("team", "binding", nil, common.Config{Release: optest.Release()})
	contexts := map[string]bool{}
	for _, object := range objects {
		if object.GetKind() != "EnvoyFilter" {
			continue
		}
		patches, _, err := unstructured.NestedSlice(object.Object, "spec", "configPatches")
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range patches {
			patch := raw.(map[string]any)
			if patch["applyTo"] != "NETWORK_FILTER" {
				continue
			}
			value, _, _ := unstructured.NestedMap(patch, "patch", "value", "typed_config")
			if value["proxy_100_continue"] != false {
				continue
			}
			name, _, _ := unstructured.NestedString(patch, "match", "listener", "filterChain", "filter", "name")
			operation, _, _ := unstructured.NestedString(patch, "patch", "operation")
			context, _, _ := unstructured.NestedString(patch, "match", "context")
			if name != "envoy.filters.network.http_connection_manager" || operation != "MERGE" {
				t.Fatal("response fence does not merge every matched HCM")
			}
			contexts[context] = true
		}
	}
	if !contexts["SIDECAR_INBOUND"] || !contexts["SIDECAR_OUTBOUND"] {
		t.Fatal("inbound and outbound HCM informational response fences are required")
	}
}
