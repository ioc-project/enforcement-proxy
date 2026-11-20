// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package install_test

import (
	"encoding/json"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"strings"
	"testing"
)

func TestProviderTransportIsInspectedScopedAndVerified(t *testing.T) {
	objects := install.ProviderTLSResources("team", "binding", []contract.ProviderTLS{{Host: "model.example", Port: 8443}})
	if len(objects) != 2 {
		t.Fatal("provider transport resources missing")
	}
	service, rule := objects[0], objects[1]
	protocol, _, _ := unstructured.NestedString(service.Object, "spec", "resolution")
	if protocol != "DNS" {
		t.Fatal("provider must resolve declared DNS host")
	}
	selector, _, _ := unstructured.NestedStringMap(rule.Object, "spec", "workloadSelector", "matchLabels")
	if selector["ioc.cisco.com/binding"] != "binding" {
		t.Fatal("TLS origin rule leaked across workloads")
	}
	encoded, _ := json.Marshal(objects)
	for _, required := range []string{`"protocol":"HTTP"`, `"targetPort":8443`, `"mode":"SIMPLE"`, `"sni":"model.example"`, `"subjectAltNames":["model.example"]`, `"caCertificates":"/etc/ssl/certs/ca-certificates.crt"`, `"insecureSkipVerify":false`} {
		if !strings.Contains(string(encoded), required) {
			t.Fatalf("missing verified transport field %s", required)
		}
	}
}
