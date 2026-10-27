package auditcodec

import (
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestBoundaryEvidenceSurvivesJournalRoundTrip(t *testing.T) {
	record := req.Record{ID: uuid.NewString(), RecordedAt: time.Now(), TraceID: "0123456789abcdef0123456789abcdef", SpanID: "3333333333333333", ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeAllowed, UpstreamInvocation: req.UpstreamCompleted, BoundaryEvidence: map[string]string{"producer": "envoy_boundary", "export_outcome": "accepted", "transport_traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}}
	decoded, err := FromProto(ToProto(record))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.BoundaryEvidence["producer"] != "envoy_boundary" || decoded.BoundaryEvidence["transport_traceparent"] != record.BoundaryEvidence["transport_traceparent"] || decoded.SpanID != "3333333333333333" {
		t.Fatalf("publication evidence lost: %+v", decoded)
	}
}
