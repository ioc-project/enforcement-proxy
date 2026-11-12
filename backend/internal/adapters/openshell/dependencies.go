// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/admission"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/correlation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/diagnostics"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

// Dependencies lets an embedding share lifecycle gates, permit pools and response telemetry.
// Nil fields select the standard per-handler implementations.
type Dependencies struct {
	ActivationGate      runtimegate.Checker
	Requests, Responses *admission.Semaphore
	Correlations        *correlation.Tracker
	Diagnostics         *diagnostics.Counter
}
