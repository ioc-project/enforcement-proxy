// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package reconciler coordinates protected adapter setup and installation lifecycle.
package reconciler

import (
	"context"
	"io"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/openshell"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	dockerruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime"
)

type ResourceKind = declaration.ResourceKind

type IdentityConfig = declaration.IdentityConfig

type ExternalIdentity = declaration.ExternalIdentity

type WorkloadIdentity = declaration.WorkloadIdentity

const (
	AgentResource    = declaration.AgentResource
	MCPResource      = declaration.MCPResource
	maxIdentityBytes = declaration.MaxIdentityBytes
)

func DecodeIdentity(reader io.Reader) (IdentityConfig, error) {
	return declaration.DecodeIdentity(reader)
}

var (
	parseWorkloadRef = declaration.ParseWorkloadRef
)

type Scope = declaration.Scope

type ObservedWorkload = declaration.ObservedWorkload

type BoundWorkload = declaration.BoundWorkload

type Binding = declaration.Binding

func Bind(config IdentityConfig, scope Scope, inventory []ObservedWorkload) (Binding, error) {
	return declaration.Bind(config, scope, inventory)
}

// The controller keeps its existing entrypoints while plan construction and
// immutable generation materialization live in their owning packages.
type ComposeModel = planmodel.ComposeModel

type ComposeHealthcheck = planmodel.ComposeHealthcheck

type ComposeService = planmodel.ComposeService

type ComposeDeploy = planmodel.ComposeDeploy

type ComposeNetworkDefinition = planmodel.ComposeNetworkDefinition

type DockerEnvoyContainment = planmodel.DockerEnvoyContainment

type ComposeNetwork = planmodel.ComposeNetwork

type ComposeDependency = planmodel.ComposeDependency

type EnvoyOptions = planmodel.EnvoyOptions

type HTTPUpstream = planmodel.HTTPUpstream

type HTTPRoute = planmodel.HTTPRoute

type VolumeMount = planmodel.VolumeMount

type WorkloadOverride = planmodel.WorkloadOverride

type HTTPPlan = planmodel.HTTPPlan

type ReplicaExpansion = planmodel.ReplicaExpansion

type ReplicaSlot = planmodel.ReplicaSlot

type ReplicaOptions = planmodel.ReplicaOptions

type DockerStartupFence = planmodel.DockerStartupFence

type OpenShellOptions = planmodel.OpenShellOptions

type OpenShellPlan = planmodel.OpenShellPlan

type OpenShellWorkload = planmodel.OpenShellWorkload

type OpenShellTunnel = planmodel.OpenShellTunnel

type MaterializedPlan = materializer.MaterializedPlan

func BuildHTTPPlan(ids IdentityConfig, model ComposeModel, opts EnvoyOptions) (HTTPPlan, error) {
	return planmodel.BuildHTTPPlan(ids, model, opts)
}

func BuildOpenShellPlan(ids IdentityConfig, model ComposeModel, opts EnvoyOptions, policy OpenShellOptions) (HTTPPlan, error) {
	return planmodel.BuildOpenShellPlan(ids, model, opts, policy)
}

func ExpandDockerReplicas(ids IdentityConfig, model ComposeModel, opts ReplicaOptions) (*ReplicaExpansion, error) {
	return planmodel.ExpandDockerReplicas(ids, model, opts)
}

func MergeReplicaOverride(plan HTTPPlan, exp *ReplicaExpansion, outputDirectory string) ([]byte, error) {
	return planmodel.MergeReplicaOverride(plan, exp, outputDirectory)
}

func MaterializeHTTPPlan(plan HTTPPlan, opts EnvoyOptions) (MaterializedPlan, error) {
	return materializer.MaterializeHTTPPlan(plan, opts)
}

func MaterializeOpenShellPlan(plan HTTPPlan, opts EnvoyOptions) (MaterializedPlan, error) {
	return materializer.MaterializeOpenShellPlan(plan, opts)
}

// Docker inventory and subprocess execution share one bounded native boundary.
type DockerRunner = docker.Runner

type CommandDockerRunner = docker.CommandRunner

type DockerSnapshot = docker.Snapshot

type DockerWorkload = docker.Workload

type DockerContainer = docker.Container

type DockerNetwork = docker.Network

func DockerInventory(ctx context.Context, runner DockerRunner, scope Scope, config IdentityConfig) (DockerSnapshot, error) {
	return docker.Inventory(ctx, runner, scope, config)
}

// OpenShellPolicy is the common inspected-policy compiler for native drivers.
// Kubernetes changes physical ownership and provisioning, not authorization.
func OpenShellPolicy(routes, telemetry []openshellmiddleware.Route, middleware string) map[string]any {
	return planmodel.OpenShellPolicy(routes, telemetry, middleware)
}

// OpenShellPolicyMatches accepts only upstream serialization defaults, never
// additional grants. Native drivers must also check the admitted policy version.
func OpenShellPolicyMatches(expected, actual []byte) bool {
	return native.PolicyMatches(expected, actual)
}

type DockerSetup = configuration.DockerSetup
type DockerDeploymentManifest = configuration.DockerDeploymentManifest
type DockerDeploymentContext = configuration.DockerDeploymentContext
type DockerRuntime = dockerruntime.DockerRuntime
type DockerStartupReceipt = dockerruntime.DockerStartupReceipt

func LoadDockerSetup(path string) (DockerSetup, error) { return configuration.LoadDockerSetup(path) }
func ReplicaFenceProcess(path string, args []string) bool {
	return dockerruntime.ReplicaFenceProcess(path, args)
}
func ReplicaFenceMounts(plan HTTPPlan, service string) []VolumeMount {
	return dockerruntime.ReplicaFenceMounts(plan, service)
}

// The command shape is shared by the concrete runtime and mixed lifecycle fixtures.
type dockerRuntimeCommand = docker.Command
