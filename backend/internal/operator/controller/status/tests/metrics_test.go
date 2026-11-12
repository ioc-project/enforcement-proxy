// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package status_test

import (
	"context"
	"testing"

	dto "github.com/prometheus/client_model/go"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	statusreport "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/status"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestFailureMetricHasOnlyFixedReasonLabels(t *testing.T) {
	c, _, _ := optest.Fixture(t)
	r := &statusreport.Reporter{Client: c}
	b := kube.Object(kube.BindingGVK, "team", kube.BindingName("mas", "agent"))
	// A status write may fail for this unpersisted fixture, but attempt metrics
	// must still contain no tenant or workload labels.
	before := failureMetric(t, "InvalidProfile")
	_ = r.Fail(context.Background(), b, "InvalidProfile")
	after := failureMetric(t, "InvalidProfile")
	if after.GetCounter().GetValue() != before.GetCounter().GetValue()+1 || len(after.GetLabel()) != 1 || after.GetLabel()[0].GetName() != "reason" {
		t.Fatalf("invalid metric: %v", after)
	}
}

func failureMetric(t *testing.T, reason string) *dto.Metric {
	t.Helper()
	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != "ioc_operator_reconciliation_failures_total" {
			continue
		}
		for _, metric := range family.Metric {
			for _, label := range metric.Label {
				if label.GetName() == "reason" && label.GetValue() == reason {
					return metric
				}
			}
		}
	}
	return &dto.Metric{}
}
