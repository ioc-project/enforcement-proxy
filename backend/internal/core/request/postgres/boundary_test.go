package postgres

import (
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"testing"
)

func TestBoundaryEvidenceSurvivesStorageMapping(t *testing.T) {
	input := req.Record{ID: "test", BoundaryEvidence: map[string]string{"export_outcome": "accepted", "producer": "envoy_boundary"}}
	output := fromModel(toModel(input), nil)
	if output.BoundaryEvidence["export_outcome"] != "accepted" || output.BoundaryEvidence["producer"] != "envoy_boundary" {
		t.Fatalf("evidence lost: %+v", output)
	}
}
