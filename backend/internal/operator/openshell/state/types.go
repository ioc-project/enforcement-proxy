// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package state

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

type Receipt struct {
	Version    int                                   `json:"version"`
	Generation string                                `json:"generation"`
	Owner      string                                `json:"owner"`
	Gateway    map[string]string                     `json:"gateway"`
	Sandboxes  map[string]native.Binding             `json:"sandboxes"`
	Tunnels    map[string]reconciler.OpenShellTunnel `json:"tunnels"`
	Released   bool                                  `json:"released,omitempty"`
	Retiring   bool                                  `json:"retiring,omitempty"`
}

func Owner(b *unstructured.Unstructured) string {
	return common.Hash([]byte(string(b.GetUID())))[:32]
}
