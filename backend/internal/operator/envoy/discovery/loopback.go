// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
)

func (r *Discovery) Loopback(ctx context.Context, dep *appsv1.Deployment) (*envoyadapter.MCPLoopback, error) {
	settings, err := r.Settings(ctx, dep)
	if err != nil {
		return nil, err
	}
	if settings["MCP_SERVER_HOST"] != "127.0.0.1" {
		return nil, nil
	}
	if settings["MCP_SERVER_PORT"] != "8001" || settings["MCP_INGRESS_PORT"] != "8002" {
		return nil, common.DiagnosticError("loopback MCP requires explicit backend 8001 and protected ingress 8002")
	}
	runtime := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		return nil, err
	}
	image := runtime.Data["MCP_GUARD_IMAGE"]
	if !common.DigestImage.MatchString(image) {
		return nil, common.DiagnosticError("loopback MCP requires a release-qualified immutable ingress guard image")
	}
	count := 0
	for _, init := range dep.Spec.Template.Spec.InitContainers {
		if init.Name == "mcp-ingress-guard" {
			if !envoyadapter.ValidMCPGuard(init, image) {
				return nil, common.DiagnosticError("MCP ingress guard differs from the release-qualified loader")
			}
			count++
		}
	}
	if count != 1 {
		return nil, common.DiagnosticError("loopback MCP requires exactly one release-qualified ingress guard init container")
	}
	return &envoyadapter.MCPLoopback{GuardImage: image, ListenerPort: 8002, BackendPort: 8001}, nil
}
