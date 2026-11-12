// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller"
)

type Config = common.Config

type Release = common.Release

type Reconciler = controller.Reconciler

type Probe = controller.Probe

type PodProbe = controller.PodProbe

type SHADiCredentialInstaller = controller.SHADiCredentialInstaller

const IdentityConfigLabel = controller.IdentityConfigLabel

var BindingGVK = controller.BindingGVK

func Object(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	return controller.Object(gvk, namespace, name)
}

func BindingName(mas, workload string) string {
	return controller.BindingName(mas, workload)
}
