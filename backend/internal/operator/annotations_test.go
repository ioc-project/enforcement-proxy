package operator

import (
	"encoding/json"
	"testing"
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
