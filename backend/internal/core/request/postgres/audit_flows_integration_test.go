package postgres

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	bffgrpc "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff/grpc"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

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
