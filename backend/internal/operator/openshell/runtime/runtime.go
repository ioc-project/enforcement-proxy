// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"strconv"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	state "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/state"
	topology "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
)

type Runtime struct {
	client.Client
	Config common.Config
	Native *native.Client
	Revoke func(context.Context, *unstructured.Unstructured, string) error
}

func NewReceipt(b *unstructured.Unstructured, plan topology.Plan) state.Receipt {
	receipt := state.Receipt{Version: 1, Generation: plan.Generation, Owner: state.Owner(b), Gateway: map[string]string{"gateway": "kubernetes", "endpoint": "https://" + b.GetName() + "-gateway." + b.GetNamespace() + ".svc:8080"}, Sandboxes: map[string]native.Binding{}, Tunnels: plan.Tunnels}
	for _, name := range kube.Keys(plan.Workloads) {
		w := plan.Workloads[name]
		for ordinal := int32(0); ordinal < w.Replicas; ordinal++ {
			key := name + "-" + strconv.Itoa(int(ordinal))
			receipt.Sandboxes[key] = native.Binding{Name: "ioc-" + common.Hash([]byte(string(b.GetUID()) + "|" + plan.Generation + "|" + key))[:15], Service: name, WorkloadRef: w.Identity.Reference}
		}
	}
	return receipt
}
