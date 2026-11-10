// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	activation "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/activation"
	statusreport "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/status"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	envoydiscovery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	participants "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/participants"
	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	nativeprobe "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/probe"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
)

const (
	ownerLabel          = "ioc.cisco.com/binding"
	hashAnnotation      = "ioc.cisco.com/configuration-hash"
	finalizer           = "ioc.cisco.com/mediation-protection"
	ownershipAnnotation = "ioc.cisco.com/owned-template-fields"
)

var (
	BindingGVK  = schema.GroupVersionKind{Group: "ioc.cisco.com", Version: "v1alpha1", Kind: "MediationBinding"}
	digestImage = common.DigestImage
	digest      = common.Digest
)

type diagnosticError = common.DiagnosticError

type Release = common.Release

type Config = common.Config

var parseRelease = common.ParseRelease

func hash(raw []byte) string { return common.Hash(raw) }

var (
	Object                     = kube.Object
	BindingName                = kube.BindingName
	contains                   = kube.Contains
	condition                  = kube.Condition
	safeName                   = kube.SafeName
	deploymentReference        = kube.DeploymentReference
	canonicalWorkloadName      = kube.WorkloadName
	matchDeploymentSelector    = kube.MatchDeploymentSelector
	validEndpointSlicePort     = kube.ValidEndpointSlicePort
	canonicalPodReady          = kube.PodReady
	patchCanonicalEnvironment  = kube.PatchEnvironment
	validateCanonicalAdmission = kube.ValidateAdmission
)

type Probe = nativeprobe.Probe

type PodProbe = nativeprobe.PodProbe

var (
	parseProfile                 = envoyadapter.ParseProfile
	parseCanonicalProfile        = envoyadapter.ParseCanonicalProfile
	validateParsedProfileRuntime = envoyadapter.ValidateProfileRuntime
	requiresInboundTLS           = envoyadapter.RequiresInboundTLS
)

var (
	resourceGVKs          = envoyadapter.ResourceGVKs
	desiredResources      = envoyadapter.DesiredResources
	activeSpanBridgePatch = envoyadapter.ActiveSpanBridgePatch
	localOriginPatch      = envoyadapter.LocalOriginPatch
)

const (
	userVolume            = envoyadapter.UserVolume
	userMount             = envoyadapter.UserMount
	proxyConfigAnnotation = envoyadapter.ProxyConfigAnnotation
)

var (
	patchTemplate                        = envoyadapter.PatchTemplate
	removeTemplate                       = envoyadapter.RemoveTemplate
	parsedLocalRouteIdentity             = envoyadapter.ParsedLocalRouteIdentity
	validateAdmittedLocalArtifacts       = envoyadapter.ValidateAdmittedLocalArtifacts
	validateProxyInjectionOwner          = envoyadapter.ValidateProxyInjectionOwner
	validateApprovedIPs                  = envoyadapter.ValidateApprovedIPs
	validateLocalPodProtection           = envoyadapter.ValidateLocalPodProtection
	sharesCredentialSource               = envoyadapter.SharesCredentialSource
	validateQualifiedRedirectIdentities  = envoyadapter.ValidateQualifiedRedirectIdentities
	validateQualifiedRedirectAnnotations = envoyadapter.ValidateQualifiedRedirectAnnotations
)

var (
	validFilterChains     = envoyadapter.ValidFilterChains
	runtimeReadiness      = envoyadapter.RuntimeReadiness
	validRuntimeGateDump  = envoyadapter.ValidRuntimeGateDump
	validActiveSpanBridge = envoyadapter.ValidActiveSpanBridge
)

type mcpLoopback = envoyadapter.MCPLoopback

var (
	validMCPGuard                  = envoyadapter.ValidMCPGuard
	validateCanonicalPodProtection = envoyadapter.ValidateCanonicalPodProtection
	validMCPLoopbackDump           = envoyadapter.ValidMCPLoopbackDump
	mcpLoopbackPatch               = envoyadapter.MCPLoopbackPatch
)

func (r *Reconciler) envoyDiscovery() *envoydiscovery.Discovery {
	return &envoydiscovery.Discovery{Reader: r, Config: r.Config}
}

const shadiCredentialWait = shadiadapter.CredentialWait

const shadiCredentialInstallScript = shadiadapter.CredentialInstallScript

var (
	shadiProjection          = shadiadapter.Projection
	shadiContainerSecurity   = shadiadapter.ContainerSecurity
	setSHADiEnv              = shadiadapter.SetEnvironment
	addSHADiVolume           = shadiadapter.AddVolume
	canonicalSHADiAPIVolumes = shadiadapter.APIVolumes
	shadiCredentialFile      = shadiadapter.CredentialFile
	shadiInitName            = shadiadapter.InitName
	shadiDirectoryName       = shadiadapter.DirectoryName
	equalSHADiInit           = shadiadapter.EqualInit
	matchingSHADiTemplate    = shadiadapter.MatchingTemplate
	matchingSHADiExecution   = shadiadapter.MatchingExecution
)

type SHADiCredentialInstaller = shadiruntime.SHADiCredentialInstaller

var canonicalSHADiTemplate = shadiruntime.Template

var canonicalSHADiVerifier = shadiruntime.Verifier

func (r *Reconciler) shadiRuntime() *shadiruntime.Runtime {
	return &shadiruntime.Runtime{Client: r, Config: r.Config, Probe: r.Probe, Revoke: func(ctx context.Context, b *unstructured.Unstructured, phase string) error {
		return r.activation().Write(ctx, b, nil, true, phase)
	}}
}

func boolPointer(v bool) *bool { return &v }

func intstrPointer(port int) *intstr.IntOrString { value := intstr.FromInt(port); return &value }

var shadiMaterialName = shadiruntime.MaterialName

func (r *Reconciler) reporter() *statusreport.Reporter {
	return &statusreport.Reporter{Client: r, Recorder: r.Recorder}
}

func (r *Reconciler) activation() *activation.Writer {
	var observation *activation.Observation
	if r.canonical != nil {
		observation = &activation.Observation{Source: r.canonical.source, ObservedAt: r.canonical.observedAt, Profiles: r.canonical.profiles, Unsupported: r.canonical.unsupported}
	}
	return &activation.Writer{Client: r, Config: r.Config, Observation: observation}
}

func (r *Reconciler) qualification() *qualification.Runtime {
	return &qualification.Runtime{Reader: r, Config: r.Config, Probe: r.Probe}
}

func (r *Reconciler) participants() *participants.Barrier {
	p := participants.Plan{}
	if r.canonical != nil {
		p = participants.Plan{Source: r.canonical.source, IDs: r.canonical.ids, Profiles: r.canonical.profiles, Members: r.canonical.members, Revision: r.canonical.revision}
	}
	return &participants.Barrier{Reader: r, Config: r.Config, Probe: r.Probe, Plan: p}
}
