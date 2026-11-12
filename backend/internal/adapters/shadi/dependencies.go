// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi

import (
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/admission"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

// Dependencies supplies an embedding-owned activation lifecycle and admission pool.
// Nil fields retain the standard per-handler implementations.
type Dependencies struct {
	ActivationGate runtimegate.Checker
	Requests       *admission.Semaphore
}
