package postgres

import (
	"context"
	"reflect"
	"testing"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func TestOptionsRejectsUnknownColumn(t *testing.T) {
	r := &Repository{}
	_, err := r.options(context.Background(), "malicious_column")
	if err == nil {
		t.Fatal("options: expected error for unknown column, got nil")
	}
}

// Losing this map would leave persisted evidence unable to identify the SLIM
// session that was submitted to CF.
func TestModelRoundTripPreservesAuditExtra(t *testing.T) {
	record := req.Record{
		ID:         "audit-extra",
		RecordedAt: time.Date(2026, time.September, 15, 12, 0, 0, 0, time.UTC),
		Extra: map[string]string{
			"ioc.transport":       "slim",
			"ioc.slim.session_id": "session-42",
		},
	}

	got := fromModel(toModel(record), nil)
	if !reflect.DeepEqual(got.Extra, record.Extra) {
		t.Fatalf("extra = %#v, want %#v", got.Extra, record.Extra)
	}
}
