// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package qualification

import (
	"encoding/json"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
)

// ValidProviderTLS qualifies active DNS endpoints, SNI, system roots and exact SANs.
func ValidProviderTLS(raw []byte, providers []contract.ProviderTLS) bool {
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	clusters := map[string]map[string]any{}
	for _, v := range arr(root, "configs") {
		dump, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if nativeConfigType(dump) != "type.googleapis.com/envoy.admin.v3.ClustersConfigDump" {
			continue
		}
		for _, key := range []string{"dynamic_active_clusters", "dynamicActiveClusters", "static_clusters", "staticClusters"} {
			for _, entry := range arr(dump, key) {
				e, ok := entry.(map[string]any)
				if !ok {
					return false
				}
				c := obj(e, "cluster")
				name, _ := c["name"].(string)
				if clusters[name] != nil {
					return false
				}
				clusters[name] = c
			}
		}
	}
	for _, p := range providers {
		c := clusters[fmt.Sprintf("outbound|80||%s", p.Host)]
		if c == nil || c["type"] != "STRICT_DNS" || obj(c, "cluster_type", "clusterType") != nil || len(arr(c, "transport_socket_matches", "transportSocketMatches")) > 0 {
			return false
		}
		socket := obj(c, "transport_socket", "transportSocket")
		tls := obj(socket, "typed_config", "typedConfig")
		if socket["name"] != "envoy.transport_sockets.tls" || nativeConfigType(tls) != "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext" || tls["sni"] != p.Host {
			return false
		}
		common := obj(tls, "common_tls_context", "commonTlsContext")
		validation := obj(common, "validation_context", "validationContext")
		combined := obj(common, "combined_validation_context", "combinedValidationContext")
		if combined != nil {
			if validation != nil {
				return false
			}
			validation = obj(combined, "default_validation_context", "defaultValidationContext")
			secret := obj(combined, "validation_context_sds_secret_config", "validationContextSdsSecretConfig")
			if secret["name"] != "file-root:/etc/ssl/certs/ca-certificates.crt" || !providerRootSecretActive(root) {
				return false
			}
			source := obj(secret, "sds_config", "sdsConfig")
			api := obj(source, "api_config_source", "apiConfigSource")
			grpc := arr(api, "grpc_services", "grpcServices")
			if len(grpc) != 1 {
				return false
			}
			service, ok := grpc[0].(map[string]any)
			if !ok {
				return false
			}
			sourceCluster := obj(service, "envoy_grpc", "envoyGrpc")
			if sourceCluster["cluster_name"] != "sds-grpc" && sourceCluster["clusterName"] != "sds-grpc" {
				return false
			}
		} else if obj(validation, "trusted_ca", "trustedCa")["filename"] != "/etc/ssl/certs/ca-certificates.crt" {
			return false
		}
		if !providerValidationContextSafe(validation) {
			return false
		}
		typed := arr(validation, "match_typed_subject_alt_names", "matchTypedSubjectAltNames")
		legacy := arr(validation, "match_subject_alt_names", "matchSubjectAltNames")
		if len(typed)+len(legacy) != 1 {
			return false
		}
		if len(typed) == 1 {
			san, ok := typed[0].(map[string]any)
			if !ok {
				return false
			}
			typ := san["san_type"]
			if typ == nil {
				typ = san["sanType"]
			}
			matcher := obj(san, "matcher")
			if typ != "DNS" || matcher["exact"] != p.Host || len(matcher) != 1 {
				return false
			}
		} else {
			matcher, ok := legacy[0].(map[string]any)
			if !ok || matcher["exact"] != p.Host || len(matcher) != 1 {
				return false
			}
		}
		endpoints := arr(obj(c, "load_assignment", "loadAssignment"), "endpoints")
		if len(endpoints) == 0 {
			return false
		}
		count := 0
		for _, locality := range endpoints {
			l, ok := locality.(map[string]any)
			if !ok {
				return false
			}
			for _, entry := range arr(l, "lb_endpoints", "lbEndpoints") {
				e, ok := entry.(map[string]any)
				if !ok {
					return false
				}
				socket := obj(obj(obj(e, "endpoint"), "address"), "socket_address", "socketAddress")
				port := socket["port_value"]
				if port == nil {
					port = socket["portValue"]
				}
				if socket["address"] != p.Host || port != float64(p.Port) {
					return false
				}
				count++
			}
		}
		if count == 0 {
			return false
		}
	}
	return true
}

// Pinned Istio serves file roots through its trusted local SDS agent. Warming
// secrets and alternate credential sources do not establish active trust.
func providerRootSecretActive(root map[string]any) bool {
	for _, entry := range arr(root, "configs") {
		dump, ok := entry.(map[string]any)
		if !ok || nativeConfigType(dump) != "type.googleapis.com/envoy.admin.v3.SecretsConfigDump" {
			continue
		}
		for _, entry := range arr(dump, "dynamic_active_secrets", "dynamicActiveSecrets") {
			active, ok := entry.(map[string]any)
			if !ok || active["name"] != "file-root:/etc/ssl/certs/ca-certificates.crt" {
				continue
			}
			secret := obj(active, "secret")
			validation := obj(secret, "validation_context", "validationContext")
			if !providerValidationContextSafe(validation) {
				return false
			}
			// Combined validation merges repeated SAN matchers. File-root SDS
			// must supply only trust roots, never alternate name grants.
			for _, key := range []string{"match_subject_alt_names", "matchSubjectAltNames", "match_typed_subject_alt_names", "matchTypedSubjectAltNames"} {
				if len(arr(validation, key)) > 0 {
					return false
				}
			}
			ca := obj(validation, "trusted_ca", "trustedCa")
			for _, key := range []string{"inline_bytes", "inlineBytes", "inline_string", "inlineString"} {
				if value, ok := ca[key].(string); ok && value != "" {
					return true
				}
			}
			return ca["filename"] == "/etc/ssl/certs/ca-certificates.crt"
		}
	}
	return false
}

// The pinned SIMPLE transport uses Envoy's default certificate validator with
// normal expiry and trust-chain checks. Alternate validators are unqualified.
func providerValidationContextSafe(validation map[string]any) bool {
	if validation == nil {
		return false
	}
	for _, key := range []string{"trust_chain_verification", "trustChainVerification"} {
		if value, present := validation[key]; present && value != "VERIFY_TRUST_CHAIN" && value != float64(0) {
			return false
		}
	}
	for _, key := range []string{"allow_expired_certificate", "allowExpiredCertificate"} {
		if value, present := validation[key]; present && value != false {
			return false
		}
	}
	for _, key := range []string{"custom_validator_config", "customValidatorConfig"} {
		if _, present := validation[key]; present {
			return false
		}
	}
	return true
}
