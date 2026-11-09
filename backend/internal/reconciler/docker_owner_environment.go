// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import "strings"

// This is the owner-facing image policy in scripts/lib/enforcement-images.sh.
// The deployment launcher disables that shared helper's demo aliases; neither
// derived process exports nor another deployment's shell selectors are inputs.
var ownerImagePolicy = []struct{ reference, tag, local, published string }{
	{"MEDIATION_CORE_IMAGE", "ENFORCEMENT_PROXY_MEDIATION_TAG", "ioc-scaling-enforcement-mediation", "ioc-scaling-enforcement-mediation"},
	{"FRONTEND_IMAGE", "ENFORCEMENT_PROXY_UI_TAG", "ioc-enforcement-proxy-ui", "ioc-scaling-enforcement-proxy-ui"},
	{"SIDECAR_IMAGE", "ENFORCEMENT_SIDECAR_TAG", "ioc-enforcement-sidecar", "ioc-scaling-enforcement-proxy-sidecar"},
	{"TRACEPARENT_WASM_IMAGE", "ENFORCEMENT_WASM_TAG", "ioc-enforcement-traceparent", "ioc-scaling-enforcement-proxy-wasm"},
	{"SHADI_VERIFIER_IMAGE", "ENFORCEMENT_SHADI_TAG", "ioc-enforcement-shadi-verifier", "ioc-scaling-enforcement-proxy-shadi-verifier"},
	{"SHADI_HOST_IMAGE", "ENFORCEMENT_SHADI_HOST_TAG", "ioc-enforcement-shadi-host", "ioc-scaling-enforcement-proxy-shadi-host"},
	{"SLIM_MCP_HOST_IMAGE", "ENFORCEMENT_SLIM_MCP_HOST_TAG", "ioc-enforcement-slim-mcp-host", "ioc-scaling-enforcement-proxy-slim-mcp-host"},
	{"OPERATOR_IMAGE", "ENFORCEMENT_OPERATOR_TAG", "ioc-operator", "ioc-scaling-enforcement-proxy-operator"},
	{"OPERATOR_DOCKER_IMAGE", "ENFORCEMENT_OPERATOR_TAG", "ioc-operator-docker", "ioc-scaling-enforcement-proxy-operator-docker"},
	{"MCP_GUARD_IMAGE", "ENFORCEMENT_MCP_GUARD_TAG", "ioc-mcp-ingress-guard", "ioc-scaling-enforcement-proxy-mcp-ingress-guard"},
	{"OPENSHELL_MIDDLEWARE_IMAGE", "ENFORCEMENT_OPENSHELL_TAG", "ioc-enforcement-openshell-middleware", "ioc-scaling-enforcement-proxy-openshell-middleware"},
}

func applyOwnerCommandEnvironment(environment map[string]string, path string) error {
	values, err := loadLiteralDotenv(path)
	if err != nil {
		return errInstallationEnvironment
	}
	for _, value := range values {
		if strings.ContainsRune(value, 0) {
			return errInstallationEnvironment
		}
	}
	mode := values["RUNTIME_IMAGES"]
	if mode == "" {
		mode = "local"
	}
	if mode != "local" && mode != "pull" {
		return errInstallationEnvironment
	}
	// Clear all selectors before overlaying this observation. Removing an explicit
	// reference must revert to current owner policy, never a prior derived export.
	for _, policy := range ownerImagePolicy {
		delete(environment, policy.reference)
		delete(environment, policy.tag)
	}
	for _, key := range []string{"RUNTIME_IMAGES", "CF_REGISTRY", "OPERATOR_DOCKER_IMAGE", "ENFORCEMENT_IMAGE_MODE", "DEMO_MEDIATION_IMAGE", "DEMO_EXPLORER_IMAGE", "DEMO_SIDECAR_IMAGE", "DEMO_WASM_IMAGE", "DEMO_SHADI_VERIFIER_IMAGE", "DEMO_SHADI_HOST_IMAGE"} {
		delete(environment, key)
	}
	for key, value := range values {
		if key != "GITHUB_TOKEN" && !strings.HasPrefix(key, "DOCKER_") && key != "PATH" && key != "HOME" {
			environment[key] = value
		}
	}
	environment["RUNTIME_IMAGES"] = mode
	registry := values["CF_REGISTRY"]
	if registry == "" {
		registry = "ghcr.io/cisco-eti"
	}
	registry = strings.TrimSuffix(registry, "/")
	for _, policy := range ownerImagePolicy {
		reference := values[policy.reference]
		if reference == "" {
			tag := values[policy.tag]
			if mode == "local" {
				if tag == "" {
					tag = "dev"
				}
				reference = policy.local + ":" + tag
			} else {
				if tag == "" {
					tag = "latest"
				}
				reference = registry + "/" + policy.published + ":" + tag
			}
		}
		environment[policy.reference] = reference
	}
	return nil
}
