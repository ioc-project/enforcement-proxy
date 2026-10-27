package operator

import (
	"encoding/json"
	"strings"
	"testing"
)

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
