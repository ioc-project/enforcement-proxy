// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"fmt"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
)

func ParseProfile(raw, mas string, development bool) (envoy.SidecarSpec, error) {
	return parseProfileRoutes(raw, mas, development, false)
}

// Only controller-generated canonical topology may contain route-free members.
// Such profiles propagate identity without claiming supported mediation coverage.
func ParseCanonicalProfile(raw, mas string, development bool) (envoy.SidecarSpec, error) {
	return parseProfileRoutes(raw, mas, development, true)
}

func parseProfileRoutes(raw, mas string, development, allowEmpty bool) (envoy.SidecarSpec, error) {
	var spec envoy.SidecarSpec
	if err := yaml.UnmarshalStrict([]byte(raw), &spec); err != nil {
		return spec, common.DiagnosticError("profile must be valid SidecarSpec YAML with only known fields and correctly typed values")
	}
	if spec.Mediation == nil || spec.Mediation.Inbound == nil || spec.Mediation.Outbound == nil || spec.Mediation.Inbound.Routes == nil || spec.Mediation.Outbound.Routes == nil {
		return spec, common.DiagnosticError("both inbound and outbound route arrays required")
	}
	count := 0
	for _, table := range []struct {
		direction string
		spec      *envoy.DirectionSpec
	}{{"inbound", spec.Mediation.Inbound}, {"outbound", spec.Mediation.Outbound}} {
		if err := (envoy.RouteTable{Direction: table.direction, Routes: table.spec.Routes, UnmatchedAction: table.spec.UnmatchedAction, ControlRoutes: table.spec.ControlRoutes}).Validate(); err != nil {
			return spec, common.DiagnosticError(table.direction + " routes: " + safeRouteDiagnostic(err))
		}
		for _, route := range table.spec.Routes {
			count++
			if route.MASID != mas {
				return spec, common.DiagnosticError("profile MAS identity does not match adoption")
			}
			if route.AllowInsecureLocal && !development {
				return spec, common.DiagnosticError("plaintext peer binding requires explicit development mode")
			}
			if route.ActivityProfile != "boundary" && route.ActivityProfile != "external" {
				return spec, common.DiagnosticError("operator routes must explicitly select boundary or external activity")
			}
		}
	}
	if count == 0 && !allowEmpty {
		return spec, common.DiagnosticError("profile contains no protected routes")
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

func ValidateProfileRuntime(spec envoy.SidecarSpec, values map[string]string, development bool) error {
	cfg, err := runtimeconfig.FromEnv(func(key string) string { return values[key] })
	if err != nil {
		return err
	}
	if !development && (cfg.CF.AllowPlaintext || (cfg.Boundary != nil && cfg.Boundary.Publisher.AllowInsecure)) {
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

func RequiresInboundTLS(spec envoy.SidecarSpec) bool {
	if spec.Mediation == nil || spec.Mediation.Inbound == nil {
		return false
	}
	for _, control := range spec.Mediation.Inbound.ControlRoutes {
		if control.SourceURISAN != "" {
			return true
		}
	}
	for _, route := range spec.Mediation.Inbound.Routes {
		if !route.AllowInsecureLocal {
			return true
		}
	}
	return false
}
