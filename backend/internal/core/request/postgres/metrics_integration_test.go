package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestMetricsPostgreSQLIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&AuditRecord{}, &AuditInjectedForm{}); err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })
	store := NewRepository(tx)
	first := time.Date(2099, time.January, 2, 10, 5, 0, 0, time.UTC)
	for _, record := range []req.Record{
		{ID: uuid.NewString(), RecordedAt: first, AppliedOutcome: req.OutcomeAllowed, ReturnedDisposition: req.ActionAllow, UpstreamInvocation: req.UpstreamCompleted, Protocol: "HTTP"},
		{ID: uuid.NewString(), RecordedAt: first.Add(time.Hour), AppliedOutcome: req.OutcomeBlocked, ReturnedDisposition: req.ActionBlock, UpstreamInvocation: req.UpstreamNotCalled, Protocol: "HTTP"},
	} {
		if err := store.Create(context.Background(), record); err != nil {
			t.Fatal(err)
		}
	}
	metrics, err := store.Metrics(context.Background(), first.Add(-30*time.Minute), first.Add(2*time.Hour), "hour")
	if err != nil {
		t.Fatal(err)
	}
	if metrics.ObservedRecords != 2 || len(metrics.Timeline) != 4 {
		t.Fatalf("metrics = %#v", metrics)
	}
	if metrics.Timeline[0].Count != 0 || metrics.Timeline[1].Count != 1 || metrics.Timeline[2].Count != 1 || metrics.Timeline[3].Count != 0 {
		t.Fatalf("timeline = %#v", metrics.Timeline)
	}
	if len(metrics.Outcomes) != 2 || metrics.Outcomes[0].Count != 1 || len(metrics.Protocols) != 1 || metrics.Protocols[0].Value != "HTTP" || metrics.Protocols[0].Count != 2 {
		t.Fatalf("breakdown = %#v", metrics)
	}
	hook := req.Record{ID: uuid.NewString(), RecordedAt: first, ReturnedDisposition: req.ActionAllow,
		AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified,
		Authorization: &req.AuthorizationContext{Point: "sender", EvaluationID: "sender-m", MessageID: "m"}}
	if err := store.Create(context.Background(), hook); err != nil {
		t.Fatal(err)
	}
	metrics, err = store.Metrics(context.Background(), first.Add(-30*time.Minute), first.Add(2*time.Hour), "hour")
	if err != nil || metrics.ObservedRecords != 3 {
		t.Fatalf("authorization metrics = %#v, error = %v", metrics, err)
	}
	counts := func(items []req.MetricCount) map[string]int64 {
		result := make(map[string]int64)
		for _, item := range items {
			result[item.Value] = item.Count
		}
		return result
	}
	outcomes, dispositions, upstream := counts(metrics.Outcomes), counts(metrics.Dispositions), counts(metrics.UpstreamInvocations)
	if outcomes["allowed"] != 1 || outcomes["unspecified"] != 1 || dispositions["allow"] != 2 || upstream["unspecified"] != 1 || upstream["completed"] != 1 {
		t.Fatalf("authorization was counted as execution: %#v", metrics)
	}
}
