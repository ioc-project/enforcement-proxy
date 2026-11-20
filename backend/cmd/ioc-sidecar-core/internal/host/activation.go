// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package host

import (
	"errors"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func ActivationGate(plugin envoy.PluginReference) (envoy.ActivationGate, error) {
	if plugin.ActivationKubernetes != nil {
		return processKubernetesActivation.Acquire(*plugin.ActivationKubernetes)
	}
	if plugin.ActivationFile == "" && plugin.ActivationEpoch == "" && plugin.ActivationGeneration == "" {
		return nil, errors.New("controller-owned runtime activation is required")
	}
	return runtimegate.NewFile(plugin.ActivationFile, plugin.ActivationEpoch, plugin.ActivationGeneration)
}
