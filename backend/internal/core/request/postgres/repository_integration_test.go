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
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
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
	t.Run("authorization evidence", func(t *testing.T) {
		r := req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), TraceID: uuid.NewString(), ReturnedDisposition: req.ActionAllow, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified, Authorization: &req.AuthorizationContext{Point: "receiver", EvaluationID: "receiver-m", MessageID: "m"}}
		r.SpanID = "0123456789abcdef"
		server := bffgrpc.NewAuditServer(bff.AuditService{Store: repo}, repo)
		if _, err := server.AppendAuditRecord(context.Background(), &api.AppendAuditRecordRequest{Record: auditcodec.ToProto(r)}); err != nil {
			t.Fatal(err)
		}
		got, err := server.GetAuditRecord(context.Background(), &api.GetAuditRecordRequest{AuditRecordId: r.ID})
		if err != nil || got.GetAuthorization().GetEvaluationId() != r.Authorization.EvaluationID || got.GetUpstreamInvocation() != api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED || got.GetSpanId() != r.SpanID {
			t.Fatalf("roundtrip %v: %v", got, err)
		}
		page, err := server.ListAuditRecords(context.Background(), &api.ListAuditRecordsRequest{TraceId: r.TraceID, SpanId: r.SpanID})
		if err != nil || len(page.GetRecords()) != 1 || page.Records[0].GetAuthorization().GetPoint() != "receiver" {
			t.Fatalf("list %v: %v", page, err)
		}
	})
	t.Run("disposition selection", func(t *testing.T) { testPersistedDispositionSelection(t, repo) })
	t.Run("activity references", func(t *testing.T) { testPersistedActivityReferences(t, repo) })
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
