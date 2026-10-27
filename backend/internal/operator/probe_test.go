package operator

import (
	"encoding/json"
	"testing"
)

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
