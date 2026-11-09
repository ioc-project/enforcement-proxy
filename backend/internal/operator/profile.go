// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
)

func parseProfile(raw, mas string, development bool) (envoy.SidecarSpec, error) {
	return parseProfileRoutes(raw, mas, development, false)
}

// Only controller-generated canonical topology may contain route-free members.
// Such profiles propagate identity without claiming supported mediation coverage.
func parseCanonicalProfile(raw, mas string, development bool) (envoy.SidecarSpec, error) {
	return parseProfileRoutes(raw, mas, development, true)
}

func parseProfileRoutes(raw, mas string, development, allowEmpty bool) (envoy.SidecarSpec, error) {
	var spec envoy.SidecarSpec
	if err := yaml.UnmarshalStrict([]byte(raw), &spec); err != nil {
		return spec, diagnosticError("profile must be valid SidecarSpec YAML with only known fields and correctly typed values")
	}
	if spec.Mediation == nil || spec.Mediation.Inbound == nil || spec.Mediation.Outbound == nil || spec.Mediation.Inbound.Routes == nil || spec.Mediation.Outbound.Routes == nil {
		return spec, diagnosticError("both inbound and outbound route arrays required")
	}
	count := 0
	for _, table := range []struct {
		direction string
		spec      *envoy.DirectionSpec
	}{{"inbound", spec.Mediation.Inbound}, {"outbound", spec.Mediation.Outbound}} {
		if err := (envoy.RouteTable{Direction: table.direction, Routes: table.spec.Routes}).Validate(); err != nil {
			return spec, diagnosticError(table.direction + " routes: " + safeRouteDiagnostic(err))
		}
		for _, route := range table.spec.Routes {
			count++
			if route.MASID != mas {
				return spec, diagnosticError("profile MAS identity does not match adoption")
			}
			if route.AllowInsecureLocal && !development {
				return spec, diagnosticError("plaintext peer binding requires explicit development mode")
			}
			if route.ActivityProfile != "boundary" && route.ActivityProfile != "external" {
				return spec, diagnosticError("operator routes must explicitly select boundary or external activity")
			}
		}
	}
	if count == 0 && !allowEmpty {
		return spec, diagnosticError("profile contains no protected routes")
	}
	return spec, nil
}

// Route validation errors may contain route paths and peer identities. Match
// known categories and return operator-owned text, never the original message.
func safeRouteDiagnostic(err error) string {
	for _, category := range []string{
		"a2a_observe requires an A2A route",
		"mcp_observe requires an MCP route",
		"unknown activity_context",
		"llm routes require activity_context http",
		"route path must be absolute",
		"complete CF and audit metadata is required",
		"duplicate route",
		"item_kind must be l9_message or tool_call",
		"unknown activity_profile",
		"invalid or duplicate JSON-RPC method",
		"upstream_cluster is required",
		"source_uri_san and allow_insecure_local are mutually exclusive",
		"an absolute source_uri_san is required",
	} {
		if strings.HasPrefix(err.Error(), "sidecar config: "+category) {
			return category
		}
	}
	return "route validation failed"
}

func validateParsedProfileRuntime(spec envoy.SidecarSpec, values map[string]string, development bool) error {
	cfg, err := runtimeconfig.FromEnv(func(key string) string { return values[key] })
	if err != nil {
		return err
	}
	if !development && (cfg.CF.AllowPlaintext || cfg.AuditJournalAllowInsecureLocal || (cfg.Boundary != nil && cfg.Boundary.Publisher.AllowInsecure)) {
		return fmt.Errorf("plaintext transports require explicit development mode")
	}
	if spec.Mediation == nil || spec.Mediation.Inbound == nil || spec.Mediation.Outbound == nil {
		return fmt.Errorf("missing mediation directions")
	}
	for _, direction := range []*envoy.DirectionSpec{spec.Mediation.Inbound, spec.Mediation.Outbound} {
		for _, route := range direction.Routes {
			if route.ActivityProfile == "boundary" && cfg.Boundary == nil {
				return fmt.Errorf("boundary profile requires an enabled publisher runtime")
			}
		}
	}
	return nil
}

// Credential material never enters annotations, status or generated resources.
func validateJournalSecret(secret *corev1.Secret, identity, allowlist string) error {
	if secret == nil || identity == "" || !contains(strings.Split(allowlist, ","), identity) {
		return fmt.Errorf("journal writer identity must be explicitly authorized")
	}
	pair, err := tls.X509KeyPair(secret.Data["tls.crt"], secret.Data["tls.key"])
	if err != nil {
		return fmt.Errorf("invalid journal client certificate/key")
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return fmt.Errorf("invalid journal certificate")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(secret.Data["ca.crt"]) {
		return fmt.Errorf("invalid journal trust roots")
	}
	intermediates := x509.NewCertPool()
	for _, raw := range pair.Certificate[1:] {
		if parsed, err := x509.ParseCertificate(raw); err == nil {
			intermediates.AddCert(parsed)
		}
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("journal client identity is not valid for client authentication")
	}
	matched := false
	for _, uri := range cert.URIs {
		if uri.String() == identity {
			matched = true
		}
	}
	if !matched {
		return fmt.Errorf("journal certificate URI SAN does not match configured writer")
	}
	if block, _ := pem.Decode(secret.Data["tls.crt"]); block == nil {
		return fmt.Errorf("journal certificate must be PEM")
	}
	return nil
}

func requiresInboundTLS(spec envoy.SidecarSpec) bool {
	if spec.Mediation == nil || spec.Mediation.Inbound == nil {
		return false
	}
	for _, route := range spec.Mediation.Inbound.Routes {
		if !route.AllowInsecureLocal {
			return true
		}
	}
	return false
}
