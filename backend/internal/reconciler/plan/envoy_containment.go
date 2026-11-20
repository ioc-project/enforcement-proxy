// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"errors"
	"slices"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

const DockerEnvoyContainmentRevision = "isolated-private-bridges-v1"

// The trusted multi-homed namespace forwards application requests in Envoy;
// it must never act as a kernel router between the private bridges.
func DockerEnvoyGatewaySysctls() map[string]string {
	return map[string]string{
		"net.ipv4.ip_forward":                       "0",
		"net.ipv4.conf.all.accept_source_route":     "0",
		"net.ipv4.conf.default.accept_source_route": "0",
		"net.ipv6.conf.all.forwarding":              "0",
	}
}

const DockerEnvoyNetworkLabel = "ioc.cisco.com/envoy-containment"

// DockerEnvoyContainment describes the physical boundary, independently of URL
// steering. IngressPeers are trusted application ingress capabilities, not
// mediated business peers; each is explicitly enrolled by installation policy.
type DockerEnvoyContainment struct {
	Revision     string                              `json:"revision"`
	Installation string                              `json:"installation"`
	GatewayOwner string                              `json:"gateway_owner"`
	Networks     map[string]ComposeNetworkDefinition `json:"networks"`
	Applications map[string]string                   `json:"applications"`            // physical service -> network key
	IngressPeers map[string][]string                 `json:"ingress_peers,omitempty"` // private network key -> trusted service names
}

func prepareDockerEnvoyContainment(exp *ReplicaExpansion, original ComposeModel, opts ReplicaOptions) error {
	boundary := &DockerEnvoyContainment{Revision: DockerEnvoyContainmentRevision, Installation: opts.Installation, GatewayOwner: opts.GatewayService, Networks: map[string]ComposeNetworkDefinition{}, Applications: map[string]string{}, IngressPeers: map[string][]string{}}
	gateway := exp.Model.Services[opts.GatewayService]
	if gateway.NetworkMode != "" {
		if !strings.HasPrefix(gateway.NetworkMode, "service:") {
			return errors.New("Envoy containment requires an independent or exact service gateway namespace")
		}
		boundary.GatewayOwner = strings.TrimPrefix(gateway.NetworkMode, "service:")
	}
	owner, exists := exp.Model.Services[boundary.GatewayOwner]
	if !exists || owner.NetworkMode != "" {
		return errors.New("Envoy gateway namespace owner must have independent bridge attachments")
	}
	if _, managed := exp.Slots[boundary.GatewayOwner]; managed {
		return errors.New("Envoy gateway namespace owner cannot be an application")
	}
	ownerNetworks := cloneComposeService(owner).Networks
	if len(ownerNetworks) == 0 {
		ownerNetworks["default"] = ComposeNetwork{}
	}
	for logical, peers := range opts.EnvoyTrustedIngressPeers {
		if _, exists := exp.Slots[logical]; !exists {
			return errors.New("trusted ingress capability names an undeclared application")
		}
		for _, peer := range peers {
			service, exists := original.Services[peer]
			if !exists || !contract.ServiceName(peer) || peer == opts.GatewayService || peer == boundary.GatewayOwner || service.NetworkMode != "" {
				return errors.New("trusted ingress peer must be an exact independent installation service")
			}
			if _, app := exp.Slots[peer]; app {
				return errors.New("business workloads cannot be trusted ingress peers")
			}
			count, err := ReplicaCount(service)
			if err != nil || count != 1 {
				return errors.New("trusted ingress peer requires exactly one instance")
			}
		}
	}
	for _, physical := range contract.SortedNames(exp.ReplicaSources) {
		logical := exp.ReplicaSources[physical]
		app := exp.Model.Services[physical]
		source := original.Services[logical]
		if source.Privileged || len(source.CapAdd) > 0 || source.PIDMode != "" || source.IPCMode != "" {
			return errors.New("Envoy application requires private namespaces and no privileges or added capabilities")
		}
		for _, field := range source.Unsupported {
			for _, denied := range []string{"devices", "device_cgroup_rules", "volumes_from", "use_api_socket", "post_start", "pre_stop", "sysctls", "gpus", "provider"} {
				if field == denied {
					return errors.New("unsupported application escape capability: " + field)
				}
			}
		}
		if len(source.Volumes) > 0 {
			return errors.New("Envoy containment does not qualify owner application mounts, including socket-capable read-only mounts")
		}
		if source.NetworkMode != "" && !(source.Environment["MCP_SERVER_HOST"] == "127.0.0.1" && source.NetworkMode == gateway.NetworkMode) {
			return errors.New("Envoy applications require independent private network namespaces")
		}
		network := "ioc-envoy-" + contract.ShortHash(opts.Installation + "|" + physical)[:20]
		if _, collision := original.Networks[network]; collision {
			return errors.New("Envoy private network key collision")
		}
		definition := ComposeNetworkDefinition{Name: original.Name + "_" + network, Driver: "bridge", Internal: true, EnableIPv6: false, DriverOpts: map[string]string{"com.docker.network.bridge.gateway_mode_ipv4": "isolated"}, Labels: map[string]string{DockerEnvoyNetworkLabel: opts.Installation, "ioc.cisco.com/application": physical}}
		boundary.Networks[network] = definition
		exp.Model.Networks[network] = definition
		boundary.Applications[physical] = network
		app.NetworkMode = ""
		app.Networks = map[string]ComposeNetwork{network: {Aliases: []string{logical, physical}}}
		app.CapDrop = []string{"ALL"}
		app.SecurityOpt = []string{"no-new-privileges:true"}
		recipe := exp.Services[physical]
		recipe["network_mode"] = composeReplace{Value: ""}
		recipe["networks"] = composeReplace{Value: app.Networks}
		recipe["cap_drop"] = composeReplace{Value: app.CapDrop}
		recipe["cap_add"] = composeReplace{Value: []string{}}
		recipe["security_opt"] = composeReplace{Value: app.SecurityOpt}
		if app.Environment["MCP_SERVER_HOST"] == "127.0.0.1" {
			app.Environment["MCP_SERVER_HOST"] = "0.0.0.0"
			env, _ := recipe["environment"].(map[string]string)
			if env == nil {
				env = map[string]string{}
			}
			env["MCP_SERVER_HOST"] = "0.0.0.0"
			recipe["environment"] = env
			// Discovery addresses the logical service; it no longer shares loopback.
			logicalService := exp.Model.Services[logical]
			logicalService.NetworkMode = ""
			logicalService.Environment["MCP_SERVER_HOST"] = "0.0.0.0"
			exp.Model.Services[logical] = logicalService
		}
		exp.Model.Services[physical] = app
		gatewayHost := opts.GatewayHost
		if gatewayHost == "" {
			gatewayHost = opts.GatewayService
		}
		aliases := []string{opts.GatewayService, gatewayHost}
		slices.Sort(aliases)
		aliases = slices.Compact(aliases)
		ownerNetworks[network] = ComposeNetwork{Aliases: aliases}
		peers := slices.Clone(opts.EnvoyTrustedIngressPeers[logical])
		slices.Sort(peers)
		peers = slices.Compact(peers)
		boundary.IngressPeers[network] = peers
		for _, peer := range peers {
			peerService := exp.Model.Services[peer]
			networks := cloneComposeService(peerService).Networks
			if len(networks) == 0 {
				networks["default"] = ComposeNetwork{}
			}
			networks[network] = ComposeNetwork{}
			peerService.Networks = networks
			// Trusted ingress starts independently before applications are released.
			// Retaining an original/fenced application's readiness dependency would
			// either invalidate the inactive-profile project or deadlock that release.
			dependencies := map[string]ComposeDependency{}
			for target, dependency := range peerService.DependsOn {
				_, fenced := exp.Startup[target]
				_, original := exp.Slots[target]
				if !fenced && !original {
					dependencies[target] = dependency
				}
			}
			peerService.DependsOn = dependencies
			exp.Model.Services[peer] = peerService
			recipe := exp.Services[peer]
			if recipe == nil {
				recipe = map[string]any{}
				exp.Services[peer] = recipe
			}
			recipe["networks"] = composeReplace{Value: networks}
			recipe["depends_on"] = composeReplace{Value: dependencies}
		}
	}
	owner.Networks = ownerNetworks
	exp.Model.Services[boundary.GatewayOwner] = owner
	recipe := exp.Services[boundary.GatewayOwner]
	if recipe == nil {
		recipe = map[string]any{}
		exp.Services[boundary.GatewayOwner] = recipe
	}
	recipe["networks"] = composeReplace{Value: ownerNetworks}
	recipe["sysctls"] = DockerEnvoyGatewaySysctls()
	exp.EnvoyContainment = boundary
	return nil
}
