// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package qualification_test

import (
	"encoding/json"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	"strings"
	"testing"
)

func TestOnlyActiveVerifiedProviderTLSQualifies(t *testing.T) {
	const valid = `{"configs":[{"@type":"type.googleapis.com/envoy.admin.v3.ClustersConfigDump","dynamic_active_clusters":[{"cluster":{"name":"outbound|80||model.example","type":"STRICT_DNS","load_assignment":{"endpoints":[{"lb_endpoints":[{"endpoint":{"address":{"socket_address":{"address":"model.example","port_value":443}}}}]}]},"transport_socket":{"name":"envoy.transport_sockets.tls","typed_config":{"@type":"type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext","sni":"model.example","common_tls_context":{"validation_context":{"trusted_ca":{"filename":"/etc/ssl/certs/ca-certificates.crt"},"match_typed_subject_alt_names":[{"san_type":"DNS","matcher":{"exact":"model.example"}}]}}}}}}]}]}`
	expected := []contract.ProviderTLS{{Host: "model.example", Port: 443}}
	if !qualification.ValidProviderTLS([]byte(valid), expected) {
		t.Fatal("valid inspected provider refused")
	}
	for name, raw := range map[string]string{
		"expired certificate":       strings.ReplaceAll(valid, `"trusted_ca":`, `"allow_expired_certificate":true,"trusted_ca":`),
		"expired certificate camel": strings.ReplaceAll(valid, `"trusted_ca":`, `"allowExpiredCertificate":true,"trusted_ca":`),
		"custom validator":          strings.ReplaceAll(valid, `"trusted_ca":`, `"custom_validator_config":{},"trusted_ca":`),
		"custom validator camel":    strings.ReplaceAll(valid, `"trusted_ca":`, `"customValidatorConfig":{},"trusted_ca":`),

		"warming":             strings.ReplaceAll(valid, "dynamic_active_clusters", "dynamic_warming_clusters"),
		"plaintext":           strings.ReplaceAll(valid, "envoy.transport_sockets.tls", "envoy.transport_sockets.raw_buffer"),
		"wrong port":          strings.ReplaceAll(valid, `"port_value":443`, `"port_value":80`),
		"wrong SNI":           strings.ReplaceAll(valid, `"sni":"model.example"`, `"sni":"other.example"`),
		"wrong SAN":           strings.ReplaceAll(valid, `"exact":"model.example"`, `"exact":"*.example"`),
		"no trust":            strings.ReplaceAll(valid, "/etc/ssl/certs/ca-certificates.crt", "/dev/null"),
		"unverified chain":    strings.ReplaceAll(valid, `"trusted_ca":`, `"trust_chain_verification":"ACCEPT_UNTRUSTED","trusted_ca":`),
		"alternative sockets": strings.ReplaceAll(valid, `"type":"STRICT_DNS"`, `"type":"STRICT_DNS","transport_socket_matches":[{}]`),
	} {
		t.Run(name, func(t *testing.T) {
			if qualification.ValidProviderTLS([]byte(raw), expected) {
				t.Fatal("unsafe provider cluster accepted")
			}
		})
	}
	var root map[string]any
	_ = json.Unmarshal([]byte(valid), &root)
	configs := root["configs"].([]any)
	cluster := configs[0].(map[string]any)["dynamic_active_clusters"].([]any)[0].(map[string]any)["cluster"].(map[string]any)
	common := cluster["transport_socket"].(map[string]any)["typed_config"].(map[string]any)["common_tls_context"].(map[string]any)
	delete(common, "validation_context")
	common["combined_validation_context"] = map[string]any{
		"default_validation_context":           map[string]any{"match_subject_alt_names": []any{map[string]any{"exact": "model.example"}}},
		"validation_context_sds_secret_config": map[string]any{"name": "file-root:/etc/ssl/certs/ca-certificates.crt", "sds_config": map[string]any{"api_config_source": map[string]any{"grpc_services": []any{map[string]any{"envoy_grpc": map[string]any{"cluster_name": "sds-grpc"}}}}}},
	}
	encoded, _ := json.Marshal(root)
	if qualification.ValidProviderTLS(encoded, expected) {
		t.Fatal("missing active SDS secret accepted")
	}
	root["configs"] = append(configs, map[string]any{"@type": "type.googleapis.com/envoy.admin.v3.SecretsConfigDump", "dynamic_active_secrets": []any{map[string]any{"name": "file-root:/etc/ssl/certs/ca-certificates.crt", "secret": map[string]any{"validation_context": map[string]any{"trusted_ca": map[string]any{"inline_bytes": "public-root-bundle"}}}}}})
	encoded, _ = json.Marshal(root)
	if !qualification.ValidProviderTLS(encoded, expected) {
		t.Fatal("pinned Istio verified SDS root refused")
	}
	for name, raw := range map[string]string{
		"SDS root widens SAN":             strings.ReplaceAll(string(encoded), `"trusted_ca":`, `"match_subject_alt_names":[{"suffix":"example"}],"trusted_ca":`),
		"SDS root widens SAN camel":       strings.ReplaceAll(string(encoded), `"trusted_ca":`, `"matchSubjectAltNames":[{"suffix":"example"}],"trusted_ca":`),
		"SDS root widens typed SAN":       strings.ReplaceAll(string(encoded), `"trusted_ca":`, `"match_typed_subject_alt_names":[{"san_type":"DNS","matcher":{"suffix":"example"}}],"trusted_ca":`),
		"SDS root widens typed SAN camel": strings.ReplaceAll(string(encoded), `"trusted_ca":`, `"matchTypedSubjectAltNames":[{"sanType":"DNS","matcher":{"suffix":"example"}}],"trusted_ca":`),

		"SDS expired root":                strings.ReplaceAll(string(encoded), `"trusted_ca":`, `"allow_expired_certificate":true,"trusted_ca":`),
		"SDS expired root camel":          strings.ReplaceAll(string(encoded), `"trusted_ca":`, `"allowExpiredCertificate":true,"trusted_ca":`),
		"SDS custom root validator":       strings.ReplaceAll(string(encoded), `"trusted_ca":`, `"custom_validator_config":{},"trusted_ca":`),
		"SDS custom root validator camel": strings.ReplaceAll(string(encoded), `"trusted_ca":`, `"customValidatorConfig":{},"trusted_ca":`),
		"SDS expired default":             strings.ReplaceAll(string(encoded), `"default_validation_context":{`, `"default_validation_context":{"allow_expired_certificate":true,`),
		"SDS custom default validator":    strings.ReplaceAll(string(encoded), `"default_validation_context":{`, `"default_validation_context":{"custom_validator_config":{},`),
	} {
		t.Run(name, func(t *testing.T) {
			if qualification.ValidProviderTLS([]byte(raw), expected) {
				t.Fatal("weakened provider certificate validation accepted")
			}
		})
	}

	if qualification.ValidProviderTLS([]byte(strings.ReplaceAll(string(encoded), "dynamic_active_secrets", "dynamic_warming_secrets")), expected) {
		t.Fatal("warming root secret accepted")
	}

	if qualification.ValidProviderTLS([]byte(`{"configs":[]}`), expected) {
		t.Fatal("missing active cluster accepted")
	}
}
