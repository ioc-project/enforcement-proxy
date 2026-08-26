package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestFiltersPropagatesDatabaseError(t *testing.T) {
	want := errors.New("database unavailable")
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 user=test dbname=test sslmode=disable"), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	db.AddError(want)
	_, err = NewRepository(db).Filters(context.Background())
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

// This test is intentionally opt-in: CI/local PostgreSQL supplies TEST_POSTGRES_DSN.
// It verifies the actual PostgreSQL migration/query path, not an in-memory substitute.
func TestRepositoryPostgreSQLIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&AuditRecord{}); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(db)
	record := req.Record{ID: "audit-integration-" + time.Now().UTC().Format("20060102150405.000000000"), RecordedAt: time.Now().UTC(), TraceID: "trace", SourceAgentID: "source", DestinationAgentID: "destination", ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeAllowed, SubmittedForm: req.CapturedForm{Body: []byte("redacted content")}, UpstreamInvocation: req.UpstreamAttempted}
	if err := repo.Create(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(context.Background(), record.ID)
	if err != nil || got.TraceID != record.TraceID || string(got.SubmittedForm.Body) != "redacted content" {
		t.Fatalf("record=%#v err=%v", got, err)
	}
	page, err := repo.List(context.Background(), req.Query{TraceID: "trace", PageSize: 10})
	if err != nil || page.Total < 1 {
		t.Fatalf("page=%#v err=%v", page, err)
	}
}
