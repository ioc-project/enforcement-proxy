// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	cfaudit "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/audit"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditjournal"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditmtls"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/settings"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	bffgrpc "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff/grpc"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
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
	if err := db.AutoMigrate(&AuditRecord{}, &AuditInjectedForm{}); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(db)
	t.Run("disposition selection", func(t *testing.T) { testPersistedDispositionSelection(t, repo) })
	t.Run("activity references", func(t *testing.T) { testPersistedActivityReferences(t, repo) })
	t.Run("sender observations", func(t *testing.T) { testPersistedSenderObservations(t, repo) })
	t.Run("applied sender metrics", func(t *testing.T) { testAppliedSenderMetrics(t, repo) })
	t.Run("middleware observations", func(t *testing.T) { testPersistedMiddlewareObservations(t, repo) })
	record := req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: "trace", SourceAgentID: "source", DestinationAgentID: "destination", Extra: map[string]string{"ioc.transport": "slim", "ioc.slim.session_id": "session-42"}, ReturnedDisposition: req.ActionModify, AppliedOutcome: req.OutcomeAllowed, SubmittedForm: req.CapturedForm{Body: []byte("redacted content")}, ModifiedForm: &req.CapturedForm{Body: []byte("modified content")}, UpstreamInvocation: req.UpstreamAttempted}
	if err := repo.Create(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(context.Background(), record); !errors.Is(err, req.ErrAlreadyExists) {
		t.Fatalf("duplicate create error = %v, want %v", err, req.ErrAlreadyExists)
	}
	conflict := record
	conflict.DispositionReason = "changed contents"
	if err := repo.Create(context.Background(), conflict); err == nil || errors.Is(err, req.ErrAlreadyExists) {
		t.Fatalf("conflicting ID was acknowledged: %v", err)
	}
	// New fingerprints retain sub-microsecond identity even though PostgreSQL
	// timestamps use microseconds; historical rows still support safe retries.
	shifted := record
	shifted.RecordedAt = record.RecordedAt.Add(time.Nanosecond)
	if err := repo.Create(context.Background(), shifted); !errors.Is(err, req.ErrRecordConflict) {
		t.Fatalf("timestamp conflict acknowledged: %v", err)
	}
	if err := db.Model(&AuditRecord{}).Where("id = ?", record.ID).UpdateColumn("content_hash", "").Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(context.Background(), record); !errors.Is(err, req.ErrAlreadyExists) {
		t.Fatalf("legacy identical retry rejected: %v", err)
	}
	if err := repo.Create(context.Background(), conflict); !errors.Is(err, req.ErrRecordConflict) {
		t.Fatalf("legacy conflict acknowledged: %v", err)
	}
	got, err := repo.Get(context.Background(), record.ID)
	if err != nil || got.TraceID != record.TraceID || got.Extra["ioc.transport"] != "slim" || got.Extra["ioc.slim.session_id"] != "session-42" || string(got.SubmittedForm.Body) != "redacted content" || got.ModifiedForm == nil || string(got.ModifiedForm.Body) != "modified content" {
		t.Fatalf("record=%#v err=%v", got, err)
	}
	injected := req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: "trace", ReturnedDisposition: req.ActionInject, AppliedOutcome: req.OutcomeAllowed, SubmittedForm: req.CapturedForm{Body: []byte("submitted")}, InjectedForms: []req.CapturedForm{{Body: []byte("first injected"), FabricOriginID: "cf", FabricOriginAttestation: "first-attestation"}, {Body: []byte("second injected"), FabricOriginID: "cf", FabricOriginAttestation: "second-attestation"}}, UpstreamInvocation: req.UpstreamAttempted}
	if err := repo.Create(context.Background(), injected); err != nil {
		t.Fatal(err)
	}
	gotInjected, err := repo.Get(context.Background(), injected.ID)
	if err != nil || len(gotInjected.InjectedForms) != 2 || string(gotInjected.InjectedForms[1].Body) != "second injected" || gotInjected.InjectedForms[1].FabricOriginAttestation != "second-attestation" {
		t.Fatalf("injected record=%#v err=%v", gotInjected, err)
	}
	page, err := repo.List(context.Background(), req.Query{TraceID: "trace", PageSize: 10})
	if err != nil || page.Total < 1 {
		t.Fatalf("page=%#v err=%v", page, err)
	}
	var listInjected *req.Record
	for i := range page.Records {
		if page.Records[i].ID == injected.ID {
			listInjected = &page.Records[i]
			break
		}
	}
	if listInjected == nil {
		t.Fatalf("injected record not found in List results")
	}
	if len(listInjected.InjectedForms) != 2 || string(listInjected.InjectedForms[0].Body) != "first injected" || string(listInjected.InjectedForms[1].Body) != "second injected" || listInjected.InjectedForms[0].FabricOriginID != "cf" {
		t.Fatalf("injected forms order in List = %#v", listInjected.InjectedForms)
	}
}

func testPersistedSenderObservations(t *testing.T, repo *Repository) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	auth := req.Record{ID: uuid.NewString(), RecordedAt: now, TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", MASID: "mas", SourceAgentID: "a", DestinationAgentID: "b", ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, Authorization: &req.AuthorizationContext{EvaluationID: uuid.NewString(), MessageID: "same-message", SendTraceID: "0123456789abcdef0123456789abcdef", SendSpanID: "fedcba9876543210", LatencyMs: 9}}
	reply := auth
	reply.ID = uuid.NewString()
	reply.Authorization = nil
	reply.ReturnedDisposition = req.ActionUnspecified
	reply.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: auth.ID, Authorization: *auth.Authorization, StartedAt: now, CompletedAt: now.Add(time.Second), LatencyMs: 1000, ResponseForm: &req.CapturedForm{Body: []byte("redacted reply"), Redacted: true, OriginalBodyBytes: 14}}
	for _, record := range []req.Record{auth, reply} {
		if err := repo.Create(context.Background(), record); err != nil {
			t.Fatal(err)
		}
		got, err := repo.Get(context.Background(), record.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Authorization != nil && *got.Authorization != *record.Authorization {
			t.Fatalf("authorization lost: %+v", got)
		}
		if record.ResponseObservation != nil && (got.ResponseObservation == nil || got.ResponseObservation.AuthorizationRecordID != auth.ID || string(got.ResponseObservation.ResponseForm.Body) != "redacted reply" || got.ModifiedForm != nil) {
			t.Fatalf("reply lost: %+v", got)
		}
	}
	page, err := repo.List(context.Background(), req.Query{AuthorizationRecordID: auth.ID})
	if err != nil || page.Total != 1 || page.Records[0].ID != reply.ID {
		t.Fatalf("linked reply query: %+v %v", page, err)
	}
}

// Exercise the public gRPC and HTTP contracts against the real persistence query.
func testPersistedDispositionSelection(t *testing.T, repo *Repository) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	traceID := uuid.NewString()
	for _, action := range []req.Action{req.ActionUnspecified, req.ActionAllow, req.ActionBlock} {
		record := req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: traceID, ReturnedDisposition: action, AppliedOutcome: req.OutcomeDegraded, UpstreamInvocation: req.UpstreamNotCalled, DegradationReason: "posture=fail_closed trigger=cf_unreachable"}
		switch action {
		case req.ActionAllow:
			record.AppliedOutcome = req.OutcomeAllowed
			record.UpstreamInvocation = req.UpstreamCompleted
			record.DegradationReason = ""
		case req.ActionBlock:
			record.AppliedOutcome = req.OutcomeBlocked
			record.DegradationReason = ""
		}
		if err := repo.Create(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	server := grpc.NewServer()
	api.RegisterAuditServiceServer(server, bffgrpc.NewAuditServer(bff.AuditService{Store: repo}, repo))
	listener := bufconn.Listen(1024 * 1024)
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///audit", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := api.NewAuditServiceClient(conn)
	mux := runtime.NewServeMux()
	if err := api.RegisterAuditServiceHandler(ctx, mux, conn); err != nil {
		t.Fatal(err)
	}
	filters, err := client.ListAuditFilters(ctx, &api.ListAuditFiltersRequest{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, option := range filters.Dispositions {
		if option.Value == "unspecified" && option.Count >= 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("unspecified missing from filters: %v", filters)
	}
	for _, tc := range []struct {
		name, query string
		request     *api.ListAuditRecordsRequest
		total       int64
		action      api.DispositionAction
	}{
		{"all", "", &api.ListAuditRecordsRequest{}, 3, 0},
		{"legacy zero", "disposition=DISPOSITION_ACTION_UNSPECIFIED", &api.ListAuditRecordsRequest{}, 3, 0},
		{"unspecified", "unspecified_disposition_only=true", &api.ListAuditRecordsRequest{UnspecifiedDispositionOnly: true}, 1, api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED},
		{"allow", "disposition=DISPOSITION_ACTION_ALLOW", &api.ListAuditRecordsRequest{Disposition: api.DispositionAction_DISPOSITION_ACTION_ALLOW}, 1, api.DispositionAction_DISPOSITION_ACTION_ALLOW},
		{"block", "disposition=DISPOSITION_ACTION_BLOCK", &api.ListAuditRecordsRequest{Disposition: api.DispositionAction_DISPOSITION_ACTION_BLOCK}, 1, api.DispositionAction_DISPOSITION_ACTION_BLOCK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.request.TraceId = traceID
			page, err := client.ListAuditRecords(ctx, tc.request)
			if err != nil {
				t.Fatal(err)
			}
			check := func(page *api.AuditRecordPage) {
				t.Helper()
				if page.TotalSize != tc.total || int64(len(page.Records)) != tc.total {
					t.Fatalf("page=%v, want %d records", page, tc.total)
				}
				for _, record := range page.Records {
					if record.TraceId != traceID || tc.total == 1 && record.ReturnedDisposition != tc.action {
						t.Fatalf("unexpected record: %v", record)
					}
				}
			}
			check(page)
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-records?trace_id="+traceID+"&"+tc.query, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", response.Code, response.Body)
			}
			httpPage := &api.AuditRecordPage{}
			if err := protojson.Unmarshal(response.Body.Bytes(), httpPage); err != nil {
				t.Fatal(err)
			}
			check(httpPage)
		})
	}
}

func testPersistedActivityReferences(t *testing.T, repo *Repository) {
	ctx := context.Background()
	traceID := uuid.NewString()
	otherTrace := uuid.NewString()
	spans := []string{"0123456789abcdef", "fedcba9876543210", ""}
	for _, span := range spans {
		record := req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: traceID, SpanID: span, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled}
		if err := repo.Create(ctx, record); err != nil {
			t.Fatal(err)
		}
		got, err := repo.Get(ctx, record.ID)
		if err != nil || got.SpanID != span {
			t.Fatalf("got=%#v err=%v", got, err)
		}
		if err := repo.Create(ctx, record); !errors.Is(err, req.ErrAlreadyExists) {
			t.Fatalf("duplicate: %v", err)
		}
	}
	if err := repo.Create(ctx, req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: otherTrace, SpanID: spans[0], ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled}); err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	api.RegisterAuditServiceServer(server, bffgrpc.NewAuditServer(bff.AuditService{Store: repo}, repo))
	listener := bufconn.Listen(1024 * 1024)
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///audit", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	mux := runtime.NewServeMux()
	if err := api.RegisterAuditServiceHandler(ctx, mux, conn); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"trace_id=" + traceID + "&span_id=" + spans[0], "trace_id=" + traceID + "&search=" + spans[1]} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-records?"+query, nil))
		var page api.AuditRecordPage
		if response.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", response.Code, response.Body)
		}
		if err := protojson.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.TotalSize != 1 || len(page.Records) != 1 || page.Records[0].TraceId != traceID || page.Records[0].SpanId == "" {
			t.Fatalf("page=%#v", &page)
		}
	}
	page, err := repo.List(ctx, req.Query{TraceID: traceID})
	if err != nil || page.Total != 3 {
		t.Fatalf("page=%#v err=%v", page, err)
	}
}

func testAppliedSenderMetrics(t *testing.T, repo *Repository) {
	ctx := context.Background()
	start := time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	tx := repo.db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })
	repo = NewRepository(tx)
	auth := req.Record{ID: uuid.NewString(), RecordedAt: start.Add(time.Minute), TraceID: uuid.NewString(), SpanID: "activity", MASID: "mas", SourceAgentID: "a", DestinationAgentID: "b", Protocol: "a2a", ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, Authorization: &req.AuthorizationContext{EvaluationID: uuid.NewString(), MessageID: "message", SendTraceID: "trace", SendSpanID: "send"}}
	reply := auth
	reply.ID = uuid.NewString()
	reply.RecordedAt = end.Add(time.Minute)
	reply.Authorization = nil
	reply.AppliedOutcome = req.OutcomeAllowed
	reply.UpstreamInvocation = req.UpstreamCompleted
	reply.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: auth.ID, Authorization: *auth.Authorization, StartedAt: auth.RecordedAt, CompletedAt: reply.RecordedAt}
	pending := auth
	pending.ID = uuid.NewString()
	a := *auth.Authorization
	a.EvaluationID = uuid.NewString()
	pending.Authorization = &a
	mismatch := reply
	mismatch.ID = uuid.NewString()
	mismatch.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: pending.ID, Authorization: *auth.Authorization}
	spoof := mismatch
	spoof.ID = uuid.NewString()
	spoof.SourceAgentID = "impostor"
	spoof.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: pending.ID, Authorization: *pending.Authorization}
	wrongDecision := spoof
	wrongDecision.ID = uuid.NewString()
	wrongDecision.SourceAgentID = auth.SourceAgentID
	wrongDecision.ReturnedDisposition = req.ActionBlock
	wrongDecision.AppliedOutcome = req.OutcomeBlocked
	wrongDecision.UpstreamInvocation = req.UpstreamNotCalled
	for _, r := range []req.Record{auth, reply, pending, mismatch, spoof, wrongDecision} {
		if err := repo.Create(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	metrics, err := repo.Metrics(ctx, start, end, "hour")
	if err != nil {
		t.Fatal(err)
	}
	if metrics.ObservedRecords != 2 {
		t.Fatalf("counted replies as decisions: %+v", metrics)
	}
	counts := map[string]int64{}
	for _, c := range metrics.Outcomes {
		counts[c.Value] = c.Count
	}
	if counts["allowed"] != 1 || counts["unspecified"] != 1 {
		t.Fatalf("application was not correlated or was counted twice: %+v", metrics)
	}
	// Duplicate reports must not multiply a decision; legacy reply-only records must not hide a confirmation.
	duplicate := reply
	duplicate.ID = uuid.NewString()
	if err := repo.Create(ctx, duplicate); err != nil {
		t.Fatal(err)
	}
	legacy := reply
	legacy.ID = uuid.NewString()
	legacy.AppliedOutcome = req.OutcomeUnspecified
	legacy.UpstreamInvocation = req.UpstreamUnspecified
	legacy.ReturnedDisposition = req.ActionUnspecified
	if err := repo.Create(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	after, err := repo.Metrics(ctx, start, end, "hour")
	if err != nil || after.ObservedRecords != 2 {
		t.Fatalf("duplicate report changed count: %+v %v", after, err)
	}
	counts = map[string]int64{}
	for _, c := range after.Outcomes {
		counts[c.Value] = c.Count
	}
	if counts["allowed"] != 1 || counts["unspecified"] != 1 {
		t.Fatalf("duplicate or legacy report changed outcome: %+v", after)
	}
	// Retain every immutable row, but count each correlated decision once.
	flow, err := repo.GetAuditFlow(ctx, auth.TraceID)
	if err != nil || flow.Summary.RecordCount != 8 || flow.Summary.Outcomes.Allowed != 1 || flow.Summary.Outcomes.Unspecified != 1 || flow.Summary.Outcomes.Blocked != 0 {
		t.Fatalf("flow counted raw evidence as decisions: %+v %v", flow, err)
	}
	var completed, unknown int64
	for _, c := range flow.Connections {
		completed += c.UpstreamCompleted
		unknown += c.UpstreamUnspecified
	}
	if completed != 1 || unknown != 1 {
		t.Fatalf("flow upstream counted twice: completed=%d unknown=%d", completed, unknown)
	}
	filtered, err := repo.ListAuditFlows(ctx, req.AuditFlowQuery{Search: auth.TraceID, Outcome: req.OutcomeBlocked})
	if err != nil || filtered.Total != 0 {
		t.Fatalf("mismatched confirmation selected blocked flow: %+v %v", filtered, err)
	}
	facets, err := repo.AuditFlowFilters(ctx, req.AuditFlowQuery{Search: auth.TraceID})
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range facets.Outcomes {
		if option.Value == "blocked" {
			t.Fatalf("mismatched confirmation leaked into facets: %+v", facets)
		}
	}
}

func TestAuditFlowsPostgreSQLIntegration(t *testing.T) {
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
	repo := NewRepository(tx)
	ctx := context.Background()
	base := time.Date(2098, 1, 1, 0, 0, 0, 0, time.UTC)
	seed := uuid.NewString()
	flowA, flowB, flowC := seed+"-a", seed+"-b", seed+"-c"
	records := []req.Record{
		{ID: uuid.NewString(), TraceID: flowA, SpanID: "shared-span", RecordedAt: base, SourceAgentID: "planner", DestinationAgentID: "executor", MASID: seed, Protocol: "A2A", Route: "/task_1", AppliedOutcome: req.OutcomeAllowed, ReturnedDisposition: req.ActionAllow, UpstreamInvocation: req.UpstreamCompleted, SubmittedForm: req.CapturedForm{Body: []byte("private-secret")}},
		{ID: uuid.NewString(), TraceID: flowA, SpanID: "shared-span", RecordedAt: base.Add(time.Second), SourceAgentID: "executor", DestinationAgentID: "tool", MASID: seed, Protocol: "MCP", Route: "/tool", AppliedOutcome: req.OutcomeBlocked, ReturnedDisposition: req.ActionBlock, UpstreamInvocation: req.UpstreamNotCalled},
		{ID: uuid.NewString(), TraceID: flowA, RecordedAt: base.Add(2 * time.Second), SourceAgentID: "executor", DestinationAgentID: "tool", MASID: seed, Protocol: "MCP", Route: "/tool", AppliedOutcome: req.OutcomeDegraded, ReturnedDisposition: req.ActionUnspecified, UpstreamInvocation: req.UpstreamAttempted},
		{ID: uuid.NewString(), TraceID: flowB, SpanID: "shared-span", RecordedAt: base.Add(3 * time.Second), SourceAgentID: "planner", DestinationAgentID: "executor", MASID: seed, Protocol: "A2A", Route: "/taskX1", AppliedOutcome: req.OutcomeAllowed, ReturnedDisposition: req.ActionAllow, UpstreamInvocation: req.UpstreamCompleted},
		{ID: uuid.NewString(), TraceID: flowC, RecordedAt: base.Add(3 * time.Second), MASID: seed, AppliedOutcome: req.OutcomeUnsupported, ReturnedDisposition: req.ActionModify, UpstreamInvocation: req.UpstreamNotCalled},
		{ID: uuid.NewString(), RecordedAt: base, MASID: seed, AppliedOutcome: req.OutcomeAllowed},
		{ID: uuid.NewString(), TraceID: " ", RecordedAt: base, MASID: seed, AppliedOutcome: req.OutcomeAllowed},
	}
	records[1].InjectedForms = []req.CapturedForm{{Body: []byte("first"), FabricOriginID: "fabric"}, {Body: []byte("second")}}
	for _, blankID := range []string{"\t", "\r\n", "\u0085\u00a0", "\u2003\u3000"} {
		records = append(records, req.Record{ID: uuid.NewString(), TraceID: blankID, MASID: seed, RecordedAt: base})
	}
	for _, record := range records {
		if err := repo.Create(ctx, record); err != nil {
			t.Fatal(err)
		}
	}

	// Filters select complete groups, not only the matching records.
	for _, q := range []req.AuditFlowQuery{
		{Search: flowA}, {MASID: seed, Outcome: req.OutcomeBlocked}, {MASID: seed, Disposition: req.ActionUnspecified},
		{MASID: seed, Protocol: "MCP"}, {MASID: seed, Search: "/task_1"},
		{MASID: seed, SourceAgentID: "planner", DestinationAgentID: "tool"},
	} {
		page, err := repo.ListAuditFlows(ctx, q)
		if err != nil || page.Total != 1 || len(page.Flows) != 1 {
			t.Fatalf("query=%+v page=%+v err=%v", q, page, err)
		}
		s := page.Flows[0]
		if s.TraceID != flowA || s.RecordCount != 3 || s.SpanCount != 1 || len(s.AgentIDs) != 3 || len(s.Protocols) != 2 || s.Outcomes.Allowed != 1 || s.Outcomes.Blocked != 1 || s.Outcomes.Degraded != 1 {
			t.Fatalf("incomplete aggregate: %+v", s)
		}
		if !s.FirstRecordedAt.Equal(base) || !s.LastRecordedAt.Equal(base.Add(2*time.Second)) || s.FirstSourceAgentID != "planner" {
			t.Fatalf("bounds/first member: %+v", s)
		}
	}
	page, err := repo.ListAuditFlows(ctx, req.AuditFlowQuery{MASID: seed, PageSize: 1})
	if err != nil || page.Total != 3 || len(page.Flows) != 1 || page.Flows[0].TraceID != flowC || page.NextOffset != 1 {
		t.Fatalf("first page=%+v err=%v", page, err)
	}
	next, err := repo.ListAuditFlows(ctx, req.AuditFlowQuery{MASID: seed, PageSize: 1, Offset: page.NextOffset})
	if err != nil || next.Total != 3 || next.Flows[0].TraceID != flowB {
		t.Fatalf("second page=%+v err=%v", next, err)
	}
	empty, err := repo.ListAuditFlows(ctx, req.AuditFlowQuery{MASID: seed, Offset: 99})
	if err != nil || empty.Total != 3 || len(empty.Flows) != 0 {
		t.Fatalf("out of range=%+v err=%v", empty, err)
	}
	for _, search := range []string{"private-secret", "%"} {
		empty, err := repo.ListAuditFlows(ctx, req.AuditFlowQuery{MASID: seed, Search: search})
		if err != nil || empty.Total != 0 {
			t.Fatalf("body/wildcard search=%q page=%+v err=%v", search, empty, err)
		}
	}
	filters, err := repo.AuditFlowFilters(ctx, req.AuditFlowQuery{MASID: seed, Outcome: req.OutcomeBlocked})
	if err != nil || filters.Totals.FlowCount != 1 || filters.Totals.RecordCount != 3 || filters.Totals.BlockedFlowCount != 1 || filters.Totals.DegradedFlowCount != 1 {
		t.Fatalf("filters=%+v err=%v", filters, err)
	}
	for _, opt := range filters.DestinationAgents {
		if opt.Count != 1 {
			t.Fatalf("option should count flows: %+v", opt)
		}
	}
	detail, err := repo.GetAuditFlow(ctx, flowA)
	if err != nil || len(detail.Connections) != 2 {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	connection := detail.Connections[0] // executor -> tool is sorted first
	if connection.RecordCount != 2 || connection.Outcomes.Blocked != 1 || connection.UpstreamCompleted != 0 || connection.UpstreamAttempted != 1 || connection.UpstreamNotCalled != 1 {
		t.Fatalf("connection=%+v", connection)
	}
	recordsPage, err := repo.ListAuditFlowRecords(ctx, flowA, 1, 0)
	if err != nil || recordsPage.Total != 3 || recordsPage.NextOffset != 1 || recordsPage.Records[0].ID != records[0].ID {
		t.Fatalf("records=%+v err=%v", recordsPage, err)
	}
	recordsPage, err = repo.ListAuditFlowRecords(ctx, flowA, 1, 1)
	if err != nil || recordsPage.Records[0].ID != records[1].ID || len(recordsPage.Records[0].InjectedForms) != 2 {
		t.Fatalf("second record=%+v err=%v", recordsPage, err)
	}
	if _, err := repo.GetAuditFlow(ctx, seed+"missing"); !errors.Is(err, req.ErrNotFound) {
		t.Fatalf("missing detail error=%v", err)
	}
	if _, err := repo.ListAuditFlowRecords(ctx, seed+"missing", 10, 0); !errors.Is(err, req.ErrNotFound) {
		t.Fatalf("missing records error=%v", err)
	}

	// Historical empty and unknown enums must use the same unspecified bucket
	// in summaries, filter discovery and selectors. Preserve other group members.
	legacyID, legacyMAS := seed+"-legacy", seed+"-legacy-mas"
	for _, outcome := range []req.Outcome{"", "future-unknown", req.OutcomeUnsupported} {
		if err := repo.Create(ctx, req.Record{ID: uuid.NewString(), TraceID: legacyID, MASID: legacyMAS, RecordedAt: base, AppliedOutcome: outcome, ReturnedDisposition: req.Action("future-unknown")}); err != nil {
			t.Fatal(err)
		}
	}
	legacyPage, err := repo.ListAuditFlows(ctx, req.AuditFlowQuery{MASID: legacyMAS, Outcome: req.OutcomeUnspecified, Disposition: req.ActionUnspecified})
	if err != nil || legacyPage.Total != 1 || legacyPage.Flows[0].RecordCount != 3 || legacyPage.Flows[0].Outcomes.Unspecified != 2 || legacyPage.Flows[0].Outcomes.Unsupported != 1 {
		t.Fatalf("legacy=%+v error=%v", legacyPage, err)
	}
	legacyFilters, err := repo.AuditFlowFilters(ctx, req.AuditFlowQuery{MASID: legacyMAS})
	if err != nil || len(legacyFilters.Dispositions) != 1 || legacyFilters.Dispositions[0].Value != "unspecified" || len(legacyFilters.Outcomes) != 2 {
		t.Fatalf("legacy filters=%+v error=%v", legacyFilters, err)
	}

	// Actual HTTP gateway contract on top of PostgreSQL, including nested filters.
	opaqueID := seed + "/literal-%2F-50%-α"
	if err := repo.Create(ctx, req.Record{ID: uuid.NewString(), TraceID: opaqueID, MASID: seed + "-opaque", RecordedAt: base, AppliedOutcome: req.OutcomeAllowed}); err != nil {
		t.Fatal(err)
	}
	mux := bffgrpc.NewHTTPGateway()
	if err := api.RegisterAuditFlowServiceHandlerServer(ctx, mux.ServeMux, bffgrpc.NewAuditFlowServer(bff.AuditFlowService{Store: repo})); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"/detail", "/audit-records"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-flows/"+url.PathEscape(opaqueID)+suffix, nil))
		if response.Code != 200 {
			t.Fatalf("opaque ID %s HTTP %d: %s", suffix, response.Code, response.Body)
		}
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-flows?selection.masId="+seed+"&selection.outcome=APPLIED_OUTCOME_BLOCKED", nil))
	var out api.ListAuditFlowsResponse
	if response.Code != 200 {
		t.Fatalf("HTTP %d: %s", response.Code, response.Body)
	}
	if err := protojson.Unmarshal(response.Body.Bytes(), &out); err != nil || out.TotalSize != 1 || out.Flows[0].RecordCount != 3 {
		t.Fatalf("gateway=%s err=%v", response.Body, err)
	}
	for _, path := range []string{"/v1/audit-flows/" + flowA + "/detail", "/v1/audit-flows/" + flowA + "/audit-records?page_size=1", "/v1/audit-flows/filters?selection.mas_id=" + seed, "/v1/audit-flows?selection.mas_id=" + legacyMAS + "&selection.unspecified_outcome_only=true&selection.unspecified_disposition_only=true"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != 200 {
			t.Fatalf("%s HTTP %d: %s", path, response.Code, response.Body)
		}
	}
	for _, path := range []string{"/v1/audit-flows?page_token=-1", "/v1/audit-flows?page_size=101", "/v1/audit-flows?selection.unspecified_disposition_only=true&selection.disposition=DISPOSITION_ACTION_ALLOW", "/v1/audit-flows?selection.unspecified_outcome_only=true&selection.outcome=APPLIED_OUTCOME_BLOCKED"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != 400 {
			t.Fatalf("%s HTTP %d, expected 400", path, response.Code)
		}
	}
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-flows/"+seed+"missing/detail", nil))
	if response.Code != 404 {
		t.Fatalf("unknown flow HTTP %d", response.Code)
	}
}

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
		{ID: uuid.NewString(), RecordedAt: first.Add(time.Hour), ResponseObservation: &req.ResponseObservation{AuthorizationRecordID: uuid.NewString()}, Protocol: "a2a"},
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
}

// Opt-in qualification through the actual published CFN and its supported read
// API. PostgreSQL and the optional outage container must be dedicated to testing.
func TestCFNAuditPipelineIntegration(t *testing.T) {
	address, httpURL := os.Getenv("TEST_CF_AUDIT_ADDRESS"), os.Getenv("TEST_CF_AUDIT_HTTP_URL")
	if address == "" || httpURL == "" {
		t.Skip("TEST_CF_AUDIT_ADDRESS/HTTP_URL are not configured")
	}
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Fatal("dedicated TEST_POSTGRES_DSN is required")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&AuditRecord{}, &AuditInjectedForm{}); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(db)
	cf := cfenforcement.NewRetryingClient(cfenforcement.Config{Address: address, AllowPlaintext: true, Timeout: 2 * time.Second})
	defer cf.Close()
	read := func() ([]cfaudit.Audit, error) {
		client := http.Client{Timeout: 2 * time.Second}
		response, err := client.Get(httpURL + "/api/internal/mgmt/audit?resource_type=ENFORCEMENT_PROXY&pageSize=100")
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return nil, fmt.Errorf("CF read: %d", response.StatusCode)
		}
		var page cfaudit.AuditListResponse
		err = json.NewDecoder(response.Body).Decode(&page)
		return page.Data, err
	}
	stored := func(t *testing.T, record req.Record, wait bool) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for {
			rows, err := read()
			count := 0
			for _, row := range rows {
				wire := new(api.AuditRecord)
				if err := protojson.Unmarshal(row.AuditInformation, wire); err != nil {
					t.Fatal(err)
				}
				if wire.AuditRecordId != record.ID {
					continue
				}
				count++
				if !proto.Equal(wire, auditcodec.ToProto(record)) {
					expected, _ := protojson.Marshal(auditcodec.ToProto(record))
					actual, _ := protojson.Marshal(wire)
					t.Fatalf("persisted contents changed for %s: want=%s got=%s", record.ID, expected, actual)
				}
			}
			if err == nil && count == 1 {
				return
			}
			if count > 1 {
				t.Fatal("CFN stored duplicate records")
			}
			if !wait || time.Now().After(deadline) {
				t.Fatalf("CFN readback count=%d error=%v", count, err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	base := req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), MASID: uuid.NewString(), SourceAgentID: "qualified-sender", DestinationAgentID: "qualified-upstream", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", Protocol: "http", SubmittedForm: req.CapturedForm{ContentType: "text/plain", Body: []byte{0, 1, 2}, OriginalBodyBytes: 3}, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled, Extra: map[string]string{"ioc.transport": "http"}, BoundaryEvidence: map[string]string{"publisher": "proxy"}}
	auth := base
	auth.ID = uuid.NewString()
	auth.SubmittedForm = req.CapturedForm{ContentType: "application/json"}
	auth.ReturnedDisposition = req.ActionAllow
	auth.AppliedOutcome = req.OutcomeUnspecified
	auth.UpstreamInvocation = req.UpstreamUnspecified
	auth.Authorization = &req.AuthorizationContext{EvaluationID: uuid.NewString(), MessageID: "same-message", SendTraceID: auth.TraceID, SendSpanID: auth.SpanID, LatencyMs: 3}
	reply := auth
	reply.ID = uuid.NewString()
	reply.Authorization = nil
	reply.ReturnedDisposition = req.ActionUnspecified
	reply.ResponseObservation = &req.ResponseObservation{AuthorizationRecordID: auth.ID, Authorization: *auth.Authorization, StartedAt: auth.RecordedAt, CompletedAt: auth.RecordedAt.Add(time.Second), LatencyMs: 1000, ResponseForm: &req.CapturedForm{}}
	t.Run("journal variants and out of order observations", func(t *testing.T) {
		var journal auditjournal.AuditJournal
		if address := os.Getenv("TEST_CF_AUDIT_JOURNAL_ADDRESS"); address != "" {
			var err error
			journal, err = auditjournal.DialAuditJournal(context.Background(), address, 8, time.Second, &liveAuditMetrics{}, auditmtls.ClientConfig{}, true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = journal.Close() })
		} else {
			journal, _ = liveCFPipeline(t, 2, repo, cf)
		}
		if err := journal.Create(context.Background(), reply); err != nil {
			t.Fatal(err)
		}
		stored(t, reply, true)
		for _, r := range []req.Record{auth, base} {
			if err := journal.Create(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			stored(t, r, true)
		}
		if _, err := repo.Get(context.Background(), base.ID); !errors.Is(err, req.ErrNotFound) {
			t.Fatalf("CFN-only wrote internally: %v", err)
		}
	})
	t.Run("identical concurrent retries and conflicting IDs", func(t *testing.T) {
		var workers sync.WaitGroup
		for i := 0; i < 8; i++ {
			workers.Add(1)
			go func() {
				defer workers.Done()
				if err := cf.AppendAuditRecord(context.Background(), base); err != nil {
					t.Error(err)
				}
			}()
		}
		workers.Wait()
		stored(t, base, false)
		conflict := base
		conflict.DispositionReason = "different contents"
		if err := cf.AppendAuditRecord(context.Background(), conflict); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("conflict acknowledged: %v", err)
		}
		stored(t, base, false)
	})
	t.Run("lost committed receipt", func(t *testing.T) {
		var calls atomic.Int32
		droppedReceipt := auditForwardFunc(func(ctx context.Context, r req.Record) error {
			if err := cf.AppendAuditRecord(ctx, r); err != nil {
				return err
			}
			if calls.Add(1) == 1 {
				return status.Error(codes.Unavailable, "injected lost receipt after CF commit")
			}
			return nil
		})
		journal, _ := liveCFPipeline(t, 2, repo, droppedReceipt)
		r := base
		r.ID = uuid.NewString()
		_ = journal.Create(context.Background(), r)
		deadline := time.Now().Add(5 * time.Second)
		for calls.Load() < 2 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if calls.Load() < 2 {
			t.Fatal("receipt loss was not retried")
		}
		stored(t, r, false)
	})
	for _, first := range []string{"local", "CFN"} {
		t.Run("dual partial "+first, func(t *testing.T) {
			local := &failingOnceLocal{Repository: repo}
			local.fail.Store(first == "CFN")
			var calls atomic.Int32
			remote := auditForwardFunc(func(ctx context.Context, r req.Record) error {
				if calls.Add(1) == 1 && first == "local" {
					return status.Error(codes.Unavailable, "injected CF outage")
				}
				return cf.AppendAuditRecord(ctx, r)
			})
			journal, _ := liveCFPipeline(t, 3, local, remote)
			r := base
			r.ID = uuid.NewString()
			_ = journal.Create(context.Background(), r)
			deadline := time.Now().Add(8 * time.Second)
			for time.Now().Before(deadline) {
				_, err := repo.Get(context.Background(), r.ID)
				if err == nil && calls.Load() >= 2 {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if _, err := repo.Get(context.Background(), r.ID); err != nil || calls.Load() < 2 {
				t.Fatalf("partial write did not retry: %v calls=%d", err, calls.Load())
			}
			stored(t, r, true)
		})
	}
	t.Run("permanent CF text rejection releases journal", func(t *testing.T) {
		journal, metrics := liveCFPipeline(t, 2, repo, cf)
		bad := base
		bad.ID = uuid.NewString()
		bad.MASID = "invalid\x00text"
		good := base
		good.ID = uuid.NewString()
		_ = journal.Create(context.Background(), bad)
		_ = journal.Create(context.Background(), good)
		stored(t, good, true)
		if metrics.dropped.Load() != 1 {
			t.Fatalf("permanent rejection was not dropped: %d", metrics.dropped.Load())
		}
	})
	if container := os.Getenv("TEST_CF_AUDIT_CONTAINER"); container != "" {
		t.Run("actual CFN outage and recovery is non gating", func(t *testing.T) {
			docker := func(action string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				defer cancel()
				out, err := exec.CommandContext(ctx, "docker", action, container).CombinedOutput()
				if err != nil {
					t.Fatalf("docker %s: %v %s", action, err, out)
				}
			}
			journal, metrics := liveCFPipeline(t, 2, repo, cf)
			docker("stop")
			defer docker("start")
			r := base
			r.ID = uuid.NewString()
			started := time.Now()
			_ = journal.Create(context.Background(), r)
			if time.Since(started) > 100*time.Millisecond {
				t.Fatal("CFN outage blocked producer enqueue")
			}
			deadline := time.Now().Add(4 * time.Second)
			for metrics.failures.Load() == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if metrics.failures.Load() == 0 {
				t.Fatal("outage never reached the real CFN client")
			}
			docker("start")
			stored(t, r, true)
		})
	}
}

type auditForwardFunc func(context.Context, req.Record) error

func (f auditForwardFunc) AppendAuditRecord(ctx context.Context, r req.Record) error {
	return f(ctx, r)
}

type failingOnceLocal struct {
	*Repository
	fail atomic.Bool
}

func (w *failingOnceLocal) Create(ctx context.Context, r req.Record) error {
	if w.fail.Swap(false) {
		return status.Error(codes.Unavailable, "injected local outage")
	}
	return w.Repository.Create(ctx, r)
}

type liveAuditMetrics struct{ dropped, failures atomic.Int64 }

func (m *liveAuditMetrics) Dropped(n int64)   { m.dropped.Add(n) }
func (m *liveAuditMetrics) DeliveryFailure()  { m.failures.Add(1) }
func (*liveAuditMetrics) QueueDepth(int64)    {}
func (*liveAuditMetrics) QueueCapacity(int64) {}
func liveCFPipeline(t *testing.T, mode api.AuditPersistenceMode, writer settings.LocalWriter, cf cfenforcement.AuditClient) (auditjournal.AuditJournal, *liveAuditMetrics) {
	t.Helper()
	store, err := settings.New(context.Background(), mode, writer, cf)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	api.RegisterAuditServiceServer(server, bffgrpc.NewAuditServer(bff.AuditService{}, store))
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	metrics := &liveAuditMetrics{}
	journal, err := auditjournal.DialAuditJournal(context.Background(), listener.Addr().String(), 8, time.Second, metrics, auditmtls.ClientConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = journal.Close() })
	return journal, metrics
}
