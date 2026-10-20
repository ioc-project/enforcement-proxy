package postgres

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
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
	record := req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: "trace", SourceAgentID: "source", DestinationAgentID: "destination", Extra: map[string]string{"ioc.transport": "slim", "ioc.slim.session_id": "session-42"}, ReturnedDisposition: req.ActionModify, AppliedOutcome: req.OutcomeAllowed, SubmittedForm: req.CapturedForm{Body: []byte("redacted content")}, ModifiedForm: &req.CapturedForm{Body: []byte("modified content")}, UpstreamInvocation: req.UpstreamAttempted}
	if err := repo.Create(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(context.Background(), record); !errors.Is(err, req.ErrAlreadyExists) {
		t.Fatalf("duplicate create error = %v, want %v", err, req.ErrAlreadyExists)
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
