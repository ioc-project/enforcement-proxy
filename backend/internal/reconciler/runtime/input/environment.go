// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package input

import (
	"errors"
	"os"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/configuration"
	envinput "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/environment"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

func Environment(setup configuration.DockerSetup, ownerAuthority bool) ([]string, error) {
	environment := map[string]string{}
	for _, setting := range os.Environ() {
		key, value, found := strings.Cut(setting, "=")
		if found {
			environment[key] = value
		}
	}
	for key, value := range setup.Environment {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return nil, errors.New("invalid Compose interpolation setting")
		}
		environment[key] = value
	}
	if ownerAuthority && setup.OwnerEnvironmentFile != "" {
		if err := ApplyOwnerEnvironment(environment, setup.OwnerEnvironmentFile); err != nil {
			return nil, err
		}
	}
	// Credentials inherited from the caller must never reach runtime Compose,
	// engine observation, mutation or event streams.
	delete(environment, "GITHUB_TOKEN")
	result := []string{}
	for _, key := range contract.SortedNames(environment) {
		result = append(result, key+"="+environment[key])
	}
	return result, nil
}

// This is the owner-facing image policy in scripts/lib/enforcement-images.sh.
// The deployment launcher disables that shared helper's demo aliases; neither
// derived process exports nor another deployment's shell selectors are inputs.
type ImagePolicy struct{ Reference, Tag, Local, Published string }

// ImagePolicies returns the supported owner image selectors as independent values.
func ImagePolicies() []ImagePolicy {
	return []ImagePolicy{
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
}

func ApplyOwnerEnvironment(environment map[string]string, path string) error {
	values, err := envinput.Load(path)
	if err != nil {
		return envinput.ErrInvalid
	}
	for _, value := range values {
		if strings.ContainsRune(value, 0) {
			return envinput.ErrInvalid
		}
	}
	mode := values["RUNTIME_IMAGES"]
	if mode == "" {
		mode = "local"
	}
	if mode != "local" && mode != "pull" {
		return envinput.ErrInvalid
	}
	// Clear all selectors before overlaying this observation. Removing an explicit
	// reference must revert to current owner policy, never a prior derived export.
	for _, policy := range ImagePolicies() {
		delete(environment, policy.Reference)
		delete(environment, policy.Tag)
	}
	for _, key := range []string{"RUNTIME_IMAGES", "ENFORCEMENT_REGISTRY", "CF_REGISTRY", "OPERATOR_DOCKER_IMAGE", "ENFORCEMENT_IMAGE_MODE", "DEMO_SIDECAR_IMAGE", "DEMO_WASM_IMAGE", "DEMO_SHADI_VERIFIER_IMAGE", "DEMO_SHADI_HOST_IMAGE"} {
		delete(environment, key)
	}
	for key, value := range values {
		if key != "GITHUB_TOKEN" && !strings.HasPrefix(key, "DOCKER_") && key != "PATH" && key != "HOME" {
			environment[key] = value
		}
	}
	environment["RUNTIME_IMAGES"] = mode
	registry := values["ENFORCEMENT_REGISTRY"]
	if registry == "" {
		registry = values["CF_REGISTRY"]
	}
	if registry == "" {
		registry = "ghcr.io/ioc-project"
	}
	registry = strings.TrimSuffix(registry, "/")
	for _, policy := range ImagePolicies() {
		reference := values[policy.Reference]
		if reference == "" {
			tag := values[policy.Tag]
			if mode == "local" {
				if tag == "" {
					tag = "dev"
				}
				reference = policy.Local + ":" + tag
			} else {
				if tag == "" {
					tag = "latest"
				}
				reference = registry + "/" + policy.Published + ":" + tag
			}
		}
		environment[policy.Reference] = reference
	}
	return nil
}
