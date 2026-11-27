// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
)

type MCPLoopback = contract.MCPLoopback

const UserVolume = contract.UserVolume

const UserMount = contract.UserMount

const ProxyConfigAnnotation = contract.ProxyConfigAnnotation

var ResourceGVKs = install.ResourceGVKs

var ValidateProxyInjectionOwner = contract.ValidateProxyInjectionOwner

var (
	ParsedLocalRouteIdentity             = qualification.ParsedLocalRouteIdentity
	ValidateAdmittedLocalArtifacts       = qualification.ValidateAdmittedLocalArtifacts
	ValidateApprovedIPs                  = qualification.ValidateApprovedIPs
	ValidateLocalPodProtection           = qualification.ValidateLocalPodProtection
	SharesCredentialSource               = qualification.SharesCredentialSource
	ValidateQualifiedRedirectIdentities  = qualification.ValidateQualifiedRedirectIdentities
	ValidateQualifiedRedirectAnnotations = qualification.ValidateQualifiedRedirectAnnotations
	ValidFilterChains                    = qualification.ValidFilterChains
	ValidFilterChainsForRuntime          = qualification.ValidFilterChainsForRuntime
	ValidEgressContainment               = qualification.ValidEgressContainment
	ValidProviderTLS                     = qualification.ValidProviderTLS
	RuntimeReadiness                     = qualification.RuntimeReadiness
	ValidActiveSpanBridge                = qualification.ValidActiveSpanBridge
	ValidRuntimeGateDump                 = qualification.ValidRuntimeGateDump
	ValidMCPGuard                        = qualification.ValidMCPGuard
	ValidateCanonicalPodProtection       = qualification.ValidateCanonicalPodProtection
	ValidMCPLoopbackDump                 = qualification.ValidMCPLoopbackDump
	DesiredResources                     = install.DesiredResources
	ActiveSpanBridgePatch                = install.ActiveSpanBridgePatch
	LocalOriginPatch                     = install.LocalOriginPatch
	PatchTemplate                        = install.PatchTemplate
	RemoveTemplate                       = install.RemoveTemplate
	MCPLoopbackPatch                     = install.MCPLoopbackPatch
)
