// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
)

type Discovery struct {
	client.Reader
	Config common.Config
}
