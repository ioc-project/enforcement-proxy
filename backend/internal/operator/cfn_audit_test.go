// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// CFN delivery shares the policy client. No journal credential or successful
// audit append is a prerequisite for staging a protected installation.
func TestCanonicalStagesWithCFNOnlyRuntimeAndPreservesCFTransportReferences(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := canonicalInputFixture(t)
	values := &corev1.ConfigMap{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, values); err != nil {
		t.Fatal(err)
	}
	for key := range values.Data {
		if strings.HasPrefix(key, "AUDIT_JOURNAL_") {
			delete(values.Data, key)
		}
	}
	values.Data["CF_ENFORCEMENT_ALLOW_PLAINTEXT"] = "false"
	values.Data["CF_ENFORCEMENT_TLS_CA_FILE"] = "/owner/cfn/ca.crt"
	values.Data["CF_ENFORCEMENT_TLS_CERT_FILE"] = "/owner/cfn/tls.crt"
	values.Data["CF_ENFORCEMENT_TLS_KEY_FILE"] = "/owner/cfn/tls.key"
	values.Data["CF_ENFORCEMENT_TLS_SERVER_NAME"] = "unavailable.cfn.example"
	values.Data["AUDIT_QUEUE_CAPACITY"] = "16"
	values.Data["AUDIT_RPC_TIMEOUT"] = "250ms"
	if err := c.Update(ctx, values); err != nil {
		t.Fatal(err)
	}
	dep.Spec.Template.Annotations[userVolume] = `{"owner-cfn":{"secret":{"secretName":"owner-cfn"}}}`
	dep.Spec.Template.Annotations[userMount] = `{"owner-cfn":{"mountPath":"/owner/cfn","readOnly":true}}`
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Template.Annotations[hashAnnotation] == "" {
		t.Fatal("CFN-only runtime did not stage installation without journal credentials")
	}
	var cfg struct {
		Metadata map[string]string `json:"proxyMetadata"`
	}
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[proxyConfigAnnotation]), &cfg); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"CF_ENFORCEMENT_TLS_CA_FILE", "CF_ENFORCEMENT_TLS_CERT_FILE", "CF_ENFORCEMENT_TLS_KEY_FILE", "CF_ENFORCEMENT_TLS_SERVER_NAME"} {
		if cfg.Metadata[key] != values.Data[key] {
			t.Fatalf("CF transport reference %s lost", key)
		}
	}
	if !strings.Contains(dep.Spec.Template.Annotations[userVolume], "owner-cfn") || !strings.Contains(dep.Spec.Template.Annotations[userMount], "/owner/cfn") {
		t.Fatal("owner CF credential projection lost")
	}
	for _, v := range dep.Spec.Template.Spec.Volumes {
		if v.Name == "ioc-journal" {
			t.Fatal("obsolete journal identity projected")
		}
	}
}

func TestRuntimeReadinessObservesCFNReceiptWithoutGatingProxy(t *testing.T) {
	loaded := `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":1},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0}`
	for _, reachable := range []string{"0", "1"} {
		ready, cfn := runtimeReadiness([]byte(loaded+`,{"name":"ioc.audit_cfn_reachable","value":`+reachable+`}]}`), "binding")
		if !ready || cfn != (reachable == "1") {
			t.Fatalf("proxy=%v cfn=%v for receipt observation %s", ready, cfn, reachable)
		}
	}
}

// The native probe has loaded filters but no committed audit receipt yet.
// Admission still depends on the real Pod and protected generation provenance.
type noAuditReceiptProbe struct{}

func (noAuditReceiptProbe) Check(context.Context, corev1.Pod, Release) (bool, bool, error) {
	return true, false, nil
}

func TestCanonicalActivationDoesNotRequireCFNAuditReceipt(t *testing.T) {
	r, c, dep, _, source := canonicalPodFixture(t)
	r.Probe = noAuditReceiptProbe{}
	dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
	if err := c.Status().Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	binding := Object(BindingGVK, dep.Namespace, BindingName(source.Name, dep.Name))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if condition(binding, "Qualified") != "True" || condition(binding, "AuditCFNReachable") != "False" {
		t.Fatalf("audit observation gated proxy qualification: %v", binding.Object["status"])
	}
	gate := binding.Object["status"].(map[string]interface{})["runtimeGate"].(map[string]interface{})
	if gate["revoked"] != false {
		t.Fatal("missing CFN receipt revoked a qualified installation")
	}
}
