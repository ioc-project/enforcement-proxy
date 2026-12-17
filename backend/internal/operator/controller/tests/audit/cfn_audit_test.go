// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
)

// CFN delivery shares the policy client. No journal credential or successful
// audit append is a prerequisite for staging a protected installation.
func TestCanonicalStagesWithCFNOnlyRuntimeAndPreservesCFTransportReferences(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := fixture.CanonicalInputFixture(t)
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
	dep.Spec.Template.Annotations[fixture.UserVolume] = `{"owner-cfn":{"secret":{"secretName":"owner-cfn"}}}`
	dep.Spec.Template.Annotations[fixture.UserMount] = `{"owner-cfn":{"mountPath":"/owner/cfn","readOnly":true}}`
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Template.Annotations[fixture.HashAnnotation] == "" {
		t.Fatal("CFN-only runtime did not stage installation without journal credentials")
	}
	var cfg struct {
		Metadata map[string]string `json:"proxyMetadata"`
	}
	if err := json.Unmarshal([]byte(dep.Spec.Template.Annotations[fixture.ProxyConfigAnnotation]), &cfg); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"CF_ENFORCEMENT_TLS_CA_FILE", "CF_ENFORCEMENT_TLS_CERT_FILE", "CF_ENFORCEMENT_TLS_KEY_FILE", "CF_ENFORCEMENT_TLS_SERVER_NAME"} {
		if cfg.Metadata[key] != values.Data[key] {
			t.Fatalf("CF transport reference %s lost", key)
		}
	}
	if !strings.Contains(dep.Spec.Template.Annotations[fixture.UserVolume], "owner-cfn") || !strings.Contains(dep.Spec.Template.Annotations[fixture.UserMount], "/owner/cfn") {
		t.Fatal("owner CF credential projection lost")
	}
	for _, v := range dep.Spec.Template.Spec.Volumes {
		if v.Name == "ioc-journal" {
			t.Fatal("obsolete journal identity projected")
		}
	}
}

// The native probe has loaded filters but no committed audit receipt yet.
// Admission still depends on the real Pod and protected generation provenance.
type noAuditReceiptProbe struct{ fixture.QualificationProbe }

func (noAuditReceiptProbe) Check(context.Context, corev1.Pod, fixture.Release) (bool, bool, error) {
	return true, false, nil
}

func TestCanonicalActivationDoesNotRequireCFNAuditReceipt(t *testing.T) {
	r, c, dep, _, source := fixture.CanonicalPodFixture(t)
	r.Probe = noAuditReceiptProbe{}
	dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
	if err := c.Status().Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if fixture.Condition(binding, "Qualified") != "True" || fixture.Condition(binding, "AuditCFNReachable") != "False" {
		t.Fatalf("audit observation gated proxy qualification: %v", binding.Object["status"])
	}
	gate := binding.Object["status"].(map[string]interface{})["runtimeGate"].(map[string]interface{})
	if gate["revoked"] != false {
		t.Fatal("missing CFN receipt revoked a qualified installation")
	}
}
