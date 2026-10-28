package operator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	dto "github.com/prometheus/client_model/go"
)

func TestSharedProxyConfigPreservesLaterForeignChanges(t *testing.T) {
	_, _, dep, _ := fixture(t)
	binding := BindingName("mas", "agent")
	values := runtimeValues()
	values["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	if err := patchTemplate(dep, binding, "hash", binding+"-profile", "", release(), values); err != nil {
		t.Fatal(err)
	}
	var config map[string]interface{}
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations["proxy.istio.io/config"]), &config)
	config["holdApplicationUntilProxyStarts"] = true
	config["proxyMetadata"].(map[string]interface{})["FOREIGN_LATER"] = "keep"
	raw, _ := json.Marshal(config)
	dep.Spec.Template.Annotations["proxy.istio.io/config"] = string(raw)
	delete(values, "ENFORCEMENT_FAILURE_POSTURE")
	if err := patchTemplate(dep, binding, "new-hash", binding+"-profile", "", release(), values); err != nil {
		t.Fatal(err)
	}
	if err := removeTemplate(dep, binding); err != nil {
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
	_, _, dep, _ := fixture(t)
	binding := BindingName("mas", "agent")
	values := runtimeValues()
	values["ENFORCEMENT_FAILURE_POSTURE"] = "fail_open"
	if err := patchTemplate(dep, binding, "hash", binding+"-profile", "", release(), values); err != nil {
		t.Fatal(err)
	}
	delete(values, "ENFORCEMENT_FAILURE_POSTURE")
	if err := patchTemplate(dep, binding, "new-hash", binding+"-profile", "", release(), values); err != nil {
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
	_, _, dep, _ := fixture(t)
	dep.Spec.Template.Annotations[userVolume] = `{"foreign":{"emptyDir":{}}}`
	dep.Spec.Template.Annotations[userMount] = `{"foreign":{"mountPath":"/foreign","readOnly":true}}`
	binding := BindingName("mas", "agent")
	if err := patchTemplate(dep, binding, "hash", binding+"-profile", "", release(), runtimeValues()); err != nil {
		t.Fatal(err)
	}
	var values map[string]map[string]interface{}
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[userMount]), &values); err != nil {
		t.Fatalf("unsupported injection annotation: %v", err)
	}
	values["later"] = map[string]interface{}{"mountPath": "/later"}
	raw, _ := json.Marshal(values)
	dep.Spec.Template.Annotations[userMount] = string(raw)
	if err := patchTemplate(dep, binding, "new-hash", binding+"-profile", "", release(), runtimeValues()); err != nil {
		t.Fatal(err)
	}
	if err := removeTemplate(dep, binding); err != nil {
		t.Fatal(err)
	}
	values = nil
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[userMount]), &values); err != nil {
		t.Fatal(err)
	}
	if len(values) != 2 || values["foreign"]["mountPath"] != "/foreign" || values["later"]["mountPath"] != "/later" {
		t.Fatalf("foreign annotations changed: %v", values)
	}
}

func TestOperatorUsesActiveSpanBridgeAndPreservesOriginalCarrier(t *testing.T) {
	objects := desiredResources("team", "binding", nil, Config{Release: release(), TelemetryProvider: "otel"})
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
	if validFilterChains(raw, "binding") {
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
		if validActiveSpanBridge(filter) {
			t.Fatalf("spoofable %s mutation qualified", kind)
		}
	}
}

func TestQualificationRequiresOrderedLoadedFiltersAndJournalEvidence(t *testing.T) {
	dump := func(filters []interface{}) []byte {
		raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{"http_filters": filters}}})
		return raw
	}
	wasm := map[string]interface{}{"name": "binding-traceparent.team", "typed_config": map[string]interface{}{"config": map[string]interface{}{"configuration": map[string]interface{}{"value": `{"mode":"preserve"}`}, "vm_config": map[string]interface{}{"code": map[string]interface{}{"local": map[string]interface{}{"filename": "/etc/sidecar/wasm/ioc_traceparent.wasm"}}}}}}
	goFilter := func(direction string) map[string]interface{} {
		return map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]interface{}{"value": `{"active_span_bridge":true,"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"` + direction + `"}`}}}
	}
	router := map[string]interface{}{"name": "envoy.filters.http.router"}
	for _, tc := range []struct {
		name    string
		filters []interface{}
		valid   bool
	}{
		{"both directions", []interface{}{wasm, bridgeTestFilter(), goFilter("inbound"), goFilter("outbound"), router}, true},
		{"one direction only", []interface{}{wasm, bridgeTestFilter(), goFilter("inbound"), router}, false},
		{"wrong order", []interface{}{goFilter("inbound"), wasm, router}, false},
		{"no wasm", []interface{}{goFilter("inbound"), router}, false},
		{"no go", []interface{}{wasm, router}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validFilterChains(dump(tc.filters), "binding"); got != tc.valid {
				t.Fatalf("qualified=%v", got)
			}
		})
	}
	if journalReachable([]byte(`{"stats":[{"name":"ioc.audit_journal_reachable","value":0}]}`)) {
		t.Fatal("unreachable journal qualified")
	}
	if !journalReachable([]byte(`{"stats":[{"name":"ioc.audit_journal_reachable","value":1}]}`)) {
		t.Fatal("successful journal delivery not recognized")
	}
	for _, key := range []string{"error_state", "errorState"} {
		rejected := map[string]interface{}{"http_filters": []interface{}{wasm, bridgeTestFilter(), goFilter("inbound"), goFilter("outbound"), router}}
		raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{
			"active_state": map[string]interface{}{"listener": map[string]interface{}{"http_filters": []interface{}{router}}},
			key:            map[string]interface{}{"failed_configuration": rejected}}}})
		if validFilterChains(raw, "binding") {
			t.Fatalf("rejected listener %s falsely qualified", key)
		}
	}
}

func TestQualificationResolvesActiveIstioTrafficExtensionWasm(t *testing.T) {
	name := "extensions.istio.io/trafficextension/team.binding-traceparent~istio-translated-wasmplugin"
	wasm := map[string]interface{}{"name": name, "config_discovery": map[string]interface{}{"type_urls": []interface{}{"type.googleapis.com/envoy.extensions.filters.http.wasm.v3.Wasm"}}}
	chain := func(direction string) map[string]interface{} {
		return map[string]interface{}{"http_filters": []interface{}{wasm, bridgeTestFilter(),
			map[string]interface{}{"name": "envoy.filters.http.golang", "typed_config": map[string]interface{}{"library_path": "/etc/sidecar/plugins/ioc_sidecar_core.so", "plugin_name": "ioc_sidecar_core", "plugin_config": map[string]interface{}{"value": `{"active_span_bridge":true,"spec_path":"/etc/sidecar/profile/sidecar-spec.yaml","direction":"` + direction + `"}`}}},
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
			if got := validFilterChains(raw, "binding"); got != tc.want {
				t.Fatalf("qualified=%v, want %v", got, tc.want)
			}
		})
	}
}

func bridgeTestFilter() map[string]interface{} {
	return activeSpanBridgePatch("SIDECAR_INBOUND")["patch"].(map[string]interface{})["value"].(map[string]interface{})
}

func TestFailureMetricHasOnlyFixedReasonLabels(t *testing.T) {
	r, _, _, _ := fixture(t)
	b := Object(BindingGVK, "team", BindingName("mas", "agent"))
	// A status write may fail for this unpersisted fixture, but attempt metrics
	// must still contain no tenant or workload labels.
	before := &dto.Metric{}
	counter := failures.WithLabelValues("InvalidProfile")
	_ = counter.Write(before)
	_ = r.fail(context.Background(), b, "InvalidProfile")
	after := &dto.Metric{}
	_ = counter.Write(after)
	if after.GetCounter().GetValue() != before.GetCounter().GetValue()+1 || len(after.GetLabel()) != 1 || after.GetLabel()[0].GetName() != "reason" {
		t.Fatalf("invalid metric: %v", after)
	}
}
