// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadiverifier

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsExposeCFNDelivery(t *testing.T) {
	m := new(deliveryMetrics)
	m.Dropped(2)
	m.DeliveryFailure()
	m.QueueDepth(3)
	m.QueueCapacity(4)
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for _, line := range []string{"ioc_audit_cfn_dropped_total 2", "ioc_audit_cfn_delivery_failures_total 1", "ioc_audit_cfn_queue_depth 3", "ioc_audit_cfn_queue_capacity 4", "ioc_audit_cfn_reachable 0"} {
		if !strings.Contains(w.Body.String(), line) {
			t.Errorf("missing metric %s", line)
		}
	}
}
