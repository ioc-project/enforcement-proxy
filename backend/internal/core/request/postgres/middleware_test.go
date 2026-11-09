// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	driverpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func middlewareRecords() (req.Record, req.Record) {
	now := time.Date(2055, 1, 2, 12, 0, 0, 0, time.UTC)
	a := req.Record{ID: uuid.NewString(), RecordedAt: now, TraceID: uuid.NewString(), SpanID: "0123456789abcdef", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", Protocol: "http", Route: "/rpc", ItemKind: "message", OperatingModel: "white-box", ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, SubmittedForm: req.CapturedForm{Body: []byte("redacted request"), Redacted: true, OriginalBodyBytes: 16}, MiddlewareAuthorization: &req.MiddlewareAuthorization{Context: req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "request-1", GatewayID: "gateway-1", SandboxID: "sandbox-1", Method: "POST", Scheme: "https", Host: "tool.example", Path: "/rpc", Port: 443}, LatencyMs: 9}}
	r := a
	r.ID, r.RecordedAt = uuid.NewString(), now.Add(time.Second)
	r.ReturnedDisposition, r.SubmittedForm = req.ActionUnspecified, req.CapturedForm{}
	r.MiddlewareAuthorization = nil
	r.MiddlewareResponseObservation = &req.MiddlewareResponseObservation{Context: a.MiddlewareAuthorization.Context, AuthorizationRecordID: a.ID, StartedAt: now, CompletedAt: r.RecordedAt, LatencyMs: 1000, StatusCode: 200, Terminal: "MIDDLEWARE_SESSION_END_REASON_NORMAL", BodyObserved: true, StreamComplete: true, ResponseForm: &req.CapturedForm{Body: []byte("redacted response"), Redacted: true, OriginalBodyBytes: 17}}
	return a, r
}

func TestMiddlewareModelRoundTrip(t *testing.T) {
	a, r := middlewareRecords()
	for _, record := range []req.Record{a, r} {
		got := fromModel(toModel(record), nil)
		if !reflect.DeepEqual(got.MiddlewareAuthorization, record.MiddlewareAuthorization) || !reflect.DeepEqual(got.MiddlewareResponseObservation, record.MiddlewareResponseObservation) {
			t.Fatalf("middleware JSONB evidence lost: %+v", got)
		}
		if got.Authorization != nil || got.ResponseObservation != nil {
			t.Fatal("middleware became a SHADi observation")
		}
	}
	legacy := toModel(req.Record{})
	if legacy.MiddlewareAuthorization != nil || legacy.MiddlewareResponseObservation != nil {
		t.Fatal("historical columns must remain NULL")
	}
}

func TestMiddlewareMigrationPreservesHistoricalRecords(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	db, err := gorm.Open(driverpostgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	schema := "audit_migration_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := tx.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Exec("SET LOCAL search_path TO " + schema).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Exec(`CREATE TABLE audit_records (id varchar(36) PRIMARY KEY, recorded_at timestamptz, trace_id text, span_id text NOT NULL DEFAULT '', "authorization" jsonb, response_observation jsonb, boundary_evidence jsonb NOT NULL DEFAULT '{}')`).Error; err != nil {
		t.Fatal(err)
	}
	legacy := []req.Record{
		{ID: uuid.NewString(), TraceID: "envoy-trace", BoundaryEvidence: map[string]string{"producer": "envoy_boundary"}},
		{ID: uuid.NewString(), TraceID: "sender-trace", Authorization: &req.AuthorizationContext{EvaluationID: "evaluation", MessageID: "message", SendTraceID: "send-trace", SendSpanID: "send-span", LatencyMs: 9}},
		{ID: uuid.NewString(), TraceID: "reply-trace", ResponseObservation: &req.ResponseObservation{AuthorizationRecordID: uuid.NewString(), ErrorCode: "transport_error"}},
	}
	for _, record := range legacy {
		m := toModel(record)
		if err := tx.Exec(`INSERT INTO audit_records (id, recorded_at, trace_id, span_id, "authorization", response_observation, boundary_evidence) VALUES (?, ?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb)`, m.ID, m.RecordedAt, m.TraceID, m.SpanID, m.Authorization, m.ResponseObservation, m.BoundaryEvidence).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.AutoMigrate(&AuditRecord{}, &AuditInjectedForm{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.AutoMigrate(&AuditRecord{}, &AuditInjectedForm{}); err != nil {
		t.Fatalf("migration is not repeatable: %v", err)
	}
	for _, record := range legacy {
		got, err := NewRepository(tx).Get(context.Background(), record.ID)
		if err != nil || got.TraceID != record.TraceID || !reflect.DeepEqual(got.Authorization, record.Authorization) || !reflect.DeepEqual(got.ResponseObservation, record.ResponseObservation) || got.BoundaryEvidence["producer"] != record.BoundaryEvidence["producer"] || got.MiddlewareAuthorization != nil || got.MiddlewareResponseObservation != nil {
			t.Fatalf("historical evidence changed during migration: %+v %v", got, err)
		}
	}
}

func testPersistedMiddlewareObservations(t *testing.T, repo *Repository) {
	ctx := context.Background()
	a, response := middlewareRecords()
	for _, record := range []req.Record{a, response} {
		if err := repo.Create(ctx, record); err != nil {
			t.Fatal(err)
		}
		if err := repo.Create(ctx, record); !errors.Is(err, req.ErrAlreadyExists) {
			t.Fatalf("retry was not deduplicated: %v", err)
		}
		got, err := repo.Get(ctx, record.ID)
		if err != nil || !reflect.DeepEqual(got.MiddlewareAuthorization, record.MiddlewareAuthorization) || !reflect.DeepEqual(got.MiddlewareResponseObservation, record.MiddlewareResponseObservation) {
			t.Fatalf("persisted middleware: %+v %v", got, err)
		}
	}
	page, err := repo.List(ctx, req.Query{AuthorizationRecordID: a.ID})
	if err != nil || page.Total != 1 || page.Records[0].ID != response.ID {
		t.Fatalf("exact linked observation: %+v %v", page, err)
	}

	// All variants remain raw evidence, but mismatching references cannot be
	// presented as observations of this particular authorization.
	mutations := map[string]func(*req.Record){
		"evaluation":  func(r *req.Record) { r.MiddlewareResponseObservation.Context.EvaluationID = "other" },
		"request":     func(r *req.Record) { r.MiddlewareResponseObservation.Context.RequestID = "other" },
		"gateway":     func(r *req.Record) { r.MiddlewareResponseObservation.Context.GatewayID = "other" },
		"sandbox":     func(r *req.Record) { r.MiddlewareResponseObservation.Context.SandboxID = "other" },
		"method":      func(r *req.Record) { r.MiddlewareResponseObservation.Context.Method = "GET" },
		"scheme":      func(r *req.Record) { r.MiddlewareResponseObservation.Context.Scheme = "http" },
		"host":        func(r *req.Record) { r.MiddlewareResponseObservation.Context.Host = "other.example" },
		"path":        func(r *req.Record) { r.MiddlewareResponseObservation.Context.Path = "/other" },
		"port":        func(r *req.Record) { r.MiddlewareResponseObservation.Context.Port = 8080 },
		"MAS":         func(r *req.Record) { r.MASID = "other" },
		"source":      func(r *req.Record) { r.SourceAgentID = "other" },
		"destination": func(r *req.Record) { r.DestinationAgentID = "other" },
		"trace":       func(r *req.Record) { r.TraceID = uuid.NewString() },
		"span":        func(r *req.Record) { r.SpanID = "fedcba9876543210" },
		"protocol":    func(r *req.Record) { r.Protocol = "a2a" },
		"route":       func(r *req.Record) { r.Route = "/other" },
		"item kind":   func(r *req.Record) { r.ItemKind = "other" },
		"model":       func(r *req.Record) { r.OperatingModel = "black-box" },
		"record UUID": func(r *req.Record) { r.MiddlewareResponseObservation.AuthorizationRecordID = uuid.NewString() },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			r := response
			o := *response.MiddlewareResponseObservation
			r.MiddlewareResponseObservation = &o
			r.ID = uuid.NewString()
			mutate(&r)
			if err := repo.Create(ctx, r); err != nil {
				t.Fatal(err)
			}
			linked, err := repo.List(ctx, req.Query{AuthorizationRecordID: a.ID})
			if err != nil || linked.Total != 1 || linked.Records[0].ID != response.ID {
				t.Fatalf("mismatched %s linked: %+v %v", name, linked, err)
			}
			got, err := repo.Get(ctx, r.ID)
			if err != nil || got.MiddlewareResponseObservation == nil {
				t.Fatalf("mismatched raw evidence lost: %+v %v", got, err)
			}
		})
	}
	metrics, err := repo.Metrics(ctx, a.RecordedAt.Add(-time.Minute), a.RecordedAt.Add(time.Minute), "hour")
	if err != nil || metrics.ObservedRecords != 1 {
		t.Fatalf("responses counted as decisions: %+v %v", metrics, err)
	}
	if !reflect.DeepEqual(metrics.Outcomes, []req.MetricCount{{Value: "unspecified", Count: 1}}) || !reflect.DeepEqual(metrics.Dispositions, []req.MetricCount{{Value: "allow", Count: 1}}) || !reflect.DeepEqual(metrics.UpstreamInvocations, []req.MetricCount{{Value: "unspecified", Count: 1}}) {
		t.Fatalf("response promoted authorization to execution: %+v", metrics)
	}
	flow, err := repo.GetAuditFlow(ctx, a.TraceID)
	if err != nil || flow.Summary.Outcomes.Unspecified != 1 || flow.Summary.Outcomes.Allowed != 0 {
		t.Fatalf("flow decisions inflated: %+v %v", flow, err)
	}
	for _, query := range []req.Query{
		{TraceID: a.TraceID, Search: "tool.example"},
		{TraceID: a.TraceID, Search: "redacted response"},
		{TraceID: "unrelated-trace", Search: "tool.example"},
	} {
		page, err := repo.List(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		if query.Search == "redacted response" || query.TraceID == "unrelated-trace" {
			if page.Total != 0 {
				t.Fatalf("search leaked capture or escaped trace filter: %+v", page)
			}
		} else if page.Total == 0 {
			t.Fatal("HTTP target not searchable")
		}
	}
	var columns []struct{ ColumnName, IsNullable, DataType string }
	if err := repo.db.Raw(`SELECT column_name, is_nullable, data_type FROM information_schema.columns WHERE table_name = 'audit_records' AND column_name IN ('middleware_authorization','middleware_response_observation')`).Scan(&columns).Error; err != nil {
		t.Fatal(err)
	}
	if len(columns) != 2 {
		t.Fatalf("middleware columns missing: %+v", columns)
	}
	for _, column := range columns {
		if column.IsNullable != "YES" || column.DataType != "jsonb" {
			t.Fatalf("not a nullable JSONB migration: %+v", column)
		}
	}
	var definition string
	if err := repo.db.Raw(`SELECT indexdef FROM pg_indexes WHERE tablename = 'audit_records' AND indexname = 'idx_audit_middleware_authorization_record'`).Scan(&definition).Error; err != nil || definition == "" {
		t.Fatalf("link index missing: %q %v", definition, err)
	}
}
