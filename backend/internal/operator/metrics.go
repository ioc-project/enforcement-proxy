// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// Reason values are fixed controller constants; tenant identifiers are never
// metric labels. Detailed workload context remains in conditions and Events.
var failures = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "ioc_operator_reconciliation_failures_total", Help: "Failed workload reconciliation attempts by fixed prerequisite reason."}, []string{"reason"})

func init() { metrics.Registry.MustRegister(failures) }
