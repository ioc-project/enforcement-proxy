// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package install

import (
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var ProviderServiceGVK = schema.GroupVersionKind{Group: "networking.istio.io", Version: "v1beta1", Kind: "ServiceEntry"}
var ProviderRuleGVK = schema.GroupVersionKind{Group: "networking.istio.io", Version: "v1beta1", Kind: "DestinationRule"}

func ProviderTLSResources(namespace, binding string, providers []contract.ProviderTLS) []*unstructured.Unstructured {
	out := []*unstructured.Unstructured{}
	for i, p := range providers {
		name := fmt.Sprintf("%s-provider-%d", binding, i)
		service := object(ProviderServiceGVK, namespace, name)
		// Multiple callers may share a provider. Identical exported DNS ServiceEntries
		// merge in Istio; each workload's TLS rule remains selector scoped.
		service.Object["spec"] = map[string]interface{}{"hosts": []interface{}{p.Host}, "exportTo": []interface{}{"."}, "location": "MESH_EXTERNAL", "resolution": "DNS", "ports": []interface{}{map[string]interface{}{"number": int64(80), "name": "http-inspected-provider", "protocol": "HTTP", "targetPort": int64(p.Port)}}}
		rule := object(ProviderRuleGVK, namespace, name)
		rule.Object["spec"] = map[string]interface{}{"host": p.Host, "exportTo": []interface{}{"."}, "workloadSelector": map[string]interface{}{"matchLabels": map[string]interface{}{ownerLabel: binding}}, "trafficPolicy": map[string]interface{}{"portLevelSettings": []interface{}{map[string]interface{}{"port": map[string]interface{}{"number": int64(80)}, "tls": map[string]interface{}{"mode": "SIMPLE", "sni": p.Host, "subjectAltNames": []interface{}{p.Host}, "caCertificates": "/etc/ssl/certs/ca-certificates.crt", "insecureSkipVerify": false}}}}}
		for _, o := range []*unstructured.Unstructured{service, rule} {
			o.SetLabels(map[string]string{ownerLabel: binding})
			out = append(out, o)
		}
	}
	return out
}
