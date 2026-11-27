// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package maslab

import "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/admission"

// Dependencies lets embeddings share the native bounded request-admission pool.
// Nil fields select the standard per-handler implementations.
type Dependencies struct {
	Requests *admission.Semaphore
}
