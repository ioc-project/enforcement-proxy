package operator

import (
	"context"
	dto "github.com/prometheus/client_model/go"
	"testing"
)

func TestFailureMetricHasOnlyFixedReasonLabels(t *testing.T) {
	r, _, _, _ := fixture(t)
	b := Object(BindingGVK, "team", BindingName("mas", "agent"))
	// A status write may fail for this unpersisted fixture, but attempt metrics
	// must still contain no tenant or workload labels.
	before := &dto.Metric{}
	counter := failures.WithLabelValues("InvalidProfile")
	_ = counter.Write(before)
	_ = r.fail(context.Background(), b, "InvalidProfile")
	after := &dto.Metric{}
	_ = counter.Write(after)
	if after.GetCounter().GetValue() != before.GetCounter().GetValue()+1 || len(after.GetLabel()) != 1 || after.GetLabel()[0].GetName() != "reason" {
		t.Fatalf("invalid metric: %v", after)
	}
}
