// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

// PublicIngressAnnotation is an administrator-owned declaration of exact public
// application endpoints. It cannot grant outbound access or nominate a cluster.
// NetworkPolicy and ingress authentication remain installation-owned controls.
const PublicIngressAnnotation = "ioc.cisco.com/public-ingress"

func addPublicIngress(dep *appsv1.Deployment, inbound *envoy.DirectionSpec) error {
	raw, exists := dep.Spec.Template.Annotations[PublicIngressAnnotation]
	if !exists {
		return nil
	}
	var entries []struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Port   int32  `json:"port"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > 8192 || decoder.Decode(&entries) != nil || len(entries) == 0 || len(entries) > 32 {
		return common.DiagnosticError("public ingress requires a bounded array of exact method/path/port declarations")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return common.DiagnosticError("public ingress has trailing input")
	}
	controls := []envoy.ControlRoute{}
	for _, entry := range entries {
		owners := 0
		for _, container := range dep.Spec.Template.Spec.Containers {
			if container.Name == "istio-proxy" || container.Name == nodeguard.HelperName {
				continue
			}
			found := false
			for _, port := range container.Ports {
				if port.ContainerPort == entry.Port && (port.Protocol == "" || port.Protocol == corev1.ProtocolTCP) {
					found = true
				}
			}
			if found {
				owners++
			}
		}
		if entry.Port < 1 || entry.Port > 65535 || entry.Port >= 15000 && entry.Port <= 15090 || owners != 1 {
			return common.DiagnosticError("public ingress must select one declared application TCP port")
		}
		controls = append(controls, envoy.ControlRoute{Method: entry.Method, Path: entry.Path, UpstreamCluster: fmt.Sprintf("inbound|%d||", entry.Port)})
	}
	// Reuse the data-plane contract, including duplicate, wildcard and business
	// route shadowing rejection, before adding any public grant.
	table := envoy.RouteTable{Direction: "inbound", Routes: inbound.Routes, UnmatchedAction: "deny", ControlRoutes: controls}
	if err := table.Validate(); err != nil {
		return common.DiagnosticError("invalid or shadowing public ingress declaration")
	}
	for _, control := range controls {
		addControl(inbound, control)
	}
	return nil
}
