// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
)

// Runtime applies SHADi resources through the authoritative client supplied by its controller.
type Runtime struct {
	client.Client
	Config common.Config
	Probe  any
	Revoke func(context.Context, *unstructured.Unstructured, string) error
}

const shadiContainersAnnotation = "ioc.cisco.com/shadi-containers"

const shadiCredentialEpoch = "ioc.cisco.com/shadi-credential-epoch"

const shadiBindingSourceUID = "ioc.cisco.com/shadi-binding-source-uid"
