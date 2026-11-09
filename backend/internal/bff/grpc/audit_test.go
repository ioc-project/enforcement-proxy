// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	gogrpc "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type failingStore struct{ err error }

func (s failingStore) Create(context.Context, req.Record) error          { return s.err }
func (s failingStore) Update(context.Context, req.Record) error          { return s.err }
func (s failingStore) Get(context.Context, string) (req.Record, error)   { return req.Record{}, s.err }
func (s failingStore) List(context.Context, req.Query) (req.Page, error) { return req.Page{}, s.err }
func (s failingStore) Filters(context.Context) (req.Filters, error)      { return req.Filters{}, s.err }

type queryStore struct{ query req.Query }

func (s *queryStore) Get(context.Context, string) (req.Record, error) {
	return req.Record{}, req.ErrNotFound
}
func (s *queryStore) List(_ context.Context, q req.Query) (req.Page, error) {
	s.query = q
	return req.Page{}, nil
}
func (*queryStore) Filters(context.Context) (req.Filters, error) { return req.Filters{}, nil }

func TestGetAuditRecordReturnsInternalForRepositoryFailure(t *testing.T) {
	server := NewAuditServer(bff.AuditService{Store: failingStore{err: errors.New("database unavailable")}}, nil)
	_, err := server.GetAuditRecord(context.Background(), &api.GetAuditRecordRequest{AuditRecordId: "audit"})
	if status.Code(err) != codes.Internal {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.Internal)
	}
}

func TestListAuditRecordsRejectsInvalidPageToken(t *testing.T) {
	server := NewAuditServer(bff.AuditService{Store: failingStore{err: errors.New("repository should not be called")}}, nil)
	_, err := server.ListAuditRecords(context.Background(), &api.ListAuditRecordsRequest{PageToken: "not-a-page-token"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.InvalidArgument)
	}
}

func TestListAuditRecordsLeavesUnspecifiedEnumsUnfiltered(t *testing.T) {
	store := &queryStore{}
	server := NewAuditServer(bff.AuditService{Store: store}, nil)
	if _, err := server.ListAuditRecords(context.Background(), &api.ListAuditRecordsRequest{}); err != nil {
		t.Fatalf("ListAuditRecords: %v", err)
	}
	if store.query.Disposition != "" || store.query.Outcome != "" {
		t.Fatalf("query=%#v, want no disposition or outcome filter", store.query)
	}
}

func TestListAuditRecordsPassesGlobalSearchToStore(t *testing.T) {
	store := &queryStore{}
	server := NewAuditServer(bff.AuditService{Store: store}, nil)
	if _, err := server.ListAuditRecords(context.Background(), &api.ListAuditRecordsRequest{Search: "executor"}); err != nil {
		t.Fatalf("ListAuditRecords: %v", err)
	}
	if store.query.Search != "executor" {
		t.Fatalf("search=%q, want executor", store.query.Search)
	}
}

type appendStore struct {
	records []req.Record
	err     error
}

func (s *appendStore) Prepare(context.Context) error { return nil }

func (s *appendStore) Create(_ context.Context, record req.Record) error {
	if s.err != nil {
		return s.err
	}
	s.records = append(s.records, record)
	return nil
}

func TestAppendAuditRecordPersistsFinalRecordIncludingDeferredForms(t *testing.T) {
	store := &appendStore{}
	server := NewAuditServer(bff.AuditService{}, store)
	recordedAt := time.Date(2026, time.September, 8, 12, 0, 0, 0, time.UTC)

	out, err := server.AppendAuditRecord(context.Background(), &api.AppendAuditRecordRequest{Record: &api.AuditRecord{
		AuditRecordId:       "c013e2dc-68ce-48ce-b85a-a23e91ac7e48",
		RecordedAt:          timestamppb.New(recordedAt),
		TraceId:             "f4e3d2c1b0a998877665544332211000",
		SubmittedForm:       &api.CapturedForm{ContentType: "application/json", Body: []byte(`{"secret":"[REDACTED]"}`), Redacted: true, OriginalBodyBytes: 24},
		Extra:               map[string]string{"ioc.transport": "slim", "ioc.slim.source": "acme/prod/triage"},
		ReturnedDisposition: api.DispositionAction_DISPOSITION_ACTION_INJECT,
		AppliedOutcome:      api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED,
		UpstreamInvocation:  api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED,
		InjectedForms: []*api.CapturedForm{
			{ContentType: "application/json", Body: []byte(`{"position":1}`), OriginalBodyBytes: 14, FabricOriginId: "cf", FabricOriginAttestation: "attested"},
			{ContentType: "application/json", Body: []byte(`{"position":2}`), OriginalBodyBytes: 14, FabricOriginId: "cf", FabricOriginAttestation: "attested"},
		},
	}})
	if err != nil {
		t.Fatalf("AppendAuditRecord: %v", err)
	}
	if out.GetAuditRecordId() != "c013e2dc-68ce-48ce-b85a-a23e91ac7e48" {
		t.Fatalf("audit_record_id = %q", out.GetAuditRecordId())
	}
	if len(store.records) != 1 {
		t.Fatalf("stored records = %d, want 1", len(store.records))
	}
	got := store.records[0]
	if got.ID != "c013e2dc-68ce-48ce-b85a-a23e91ac7e48" || !got.RecordedAt.Equal(recordedAt) || got.TraceID != "f4e3d2c1b0a998877665544332211000" {
		t.Fatalf("stored record = %#v", got)
	}
	if len(got.InjectedForms) != 2 || string(got.InjectedForms[1].Body) != `{"position":2}` {
		t.Fatalf("deferred forms = %#v", got)
	}
	if got.Extra["ioc.transport"] != "slim" || got.Extra["ioc.slim.source"] != "acme/prod/triage" {
		t.Fatalf("extra = %#v", got.Extra)
	}
}

func TestAppendAuditRecordPersistsModifiedForm(t *testing.T) {
	store := &appendStore{}
	request := validAppendRequest()
	request.Record.AuditRecordId = "1ee01f57-bbc1-471f-b4eb-ec0917f56aaf"
	request.Record.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_MODIFY
	request.Record.DispositionReason = "policy"
	request.Record.ModifiedForm = &api.CapturedForm{ContentType: "application/json", Body: []byte(`{"revised":true}`), OriginalBodyBytes: 16}
	if _, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), request); err != nil {
		t.Fatalf("AppendAuditRecord: %v", err)
	}
	if len(store.records) != 1 || store.records[0].ModifiedForm == nil || string(store.records[0].ModifiedForm.Body) != `{"revised":true}` {
		t.Fatalf("stored records = %#v", store.records)
	}
}

func TestAppendAuditRecordReturnsAlreadyExistsWithoutOverwriting(t *testing.T) {
	store := &appendStore{err: req.ErrAlreadyExists}
	server := NewAuditServer(bff.AuditService{}, store)
	_, err := server.AppendAuditRecord(context.Background(), validAppendRequest())
	if status.Code(err) != codes.AlreadyExists {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.AlreadyExists)
	}
	if len(store.records) != 0 {
		t.Fatalf("stored records = %d, want 0", len(store.records))
	}
}

func TestAppendAuditRecordRejectsBlockThatCouldHaveReachedUpstream(t *testing.T) {
	blockBase := func() *api.AppendAuditRecordRequest {
		r := validAppendRequest()
		r.Record.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_BLOCK
		r.Record.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED
		return r
	}
	tests := []struct {
		name     string
		upstream api.UpstreamInvocationState
	}{
		{"completed", api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED},
		{"attempted", api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_ATTEMPTED},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := blockBase()
			request.Record.UpstreamInvocation = test.upstream
			store := &appendStore{}
			_, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), request)
			if status.Code(err) != codes.InvalidArgument {
				t.Fatalf("code = %s, want %s", status.Code(err), codes.InvalidArgument)
			}
			if len(store.records) != 0 {
				t.Fatalf("stored records = %d, want 0", len(store.records))
			}
		})
	}
}

func TestAppendAuditRecordAcceptsBlockWithNoReasonUntilCFProvidesOne(t *testing.T) {
	store := &appendStore{}
	r := validAppendRequest()
	r.Record.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_BLOCK
	r.Record.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED
	r.Record.UpstreamInvocation = api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED
	if _, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), r); err != nil {
		t.Fatalf("AppendAuditRecord: %v", err)
	}
}

func TestAppendAuditRecordAcceptsModifyWithNoReasonUntilCFProvidesOne(t *testing.T) {
	store := &appendStore{}
	r := validAppendRequest()
	r.Record.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_MODIFY
	r.Record.ModifiedForm = &api.CapturedForm{Body: []byte("modified")}
	if _, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), r); err != nil {
		t.Fatalf("AppendAuditRecord: %v", err)
	}
}

func TestAppendAuditRecordRejectsFormsThatDoNotMatchDisposition(t *testing.T) {
	request := validAppendRequest()
	request.Record.ModifiedForm = &api.CapturedForm{Body: []byte("modified"), OriginalBodyBytes: 8}
	store := &appendStore{}
	_, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), request)
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.InvalidArgument)
	}
	if len(store.records) != 0 {
		t.Fatalf("stored records = %d, want 0", len(store.records))
	}
}

func TestAppendAuditRecordRejectsInjectedFormWithoutFabricProvenance(t *testing.T) {
	request := validAppendRequest()
	request.Record.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_INJECT
	request.Record.InjectedForms = []*api.CapturedForm{{Body: []byte("injected")}}
	_, err := NewAuditServer(bff.AuditService{}, &appendStore{}).AppendAuditRecord(context.Background(), request)
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want InvalidArgument", status.Code(err))
	}
}

func TestAppendAuditRecordRejectsNonCanonicalUUID(t *testing.T) {
	request := validAppendRequest()
	request.Record.AuditRecordId = "urn:uuid:c013e2dc-68ce-48ce-b85a-a23e91ac7e48"
	_, err := NewAuditServer(bff.AuditService{}, &appendStore{}).AppendAuditRecord(context.Background(), request)
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want InvalidArgument", status.Code(err))
	}
}

func TestAppendAuditRecordAllowsUpstreamAttemptedButNotCompleted(t *testing.T) {
	request := validAppendRequest()
	request.Record.UpstreamInvocation = api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_ATTEMPTED
	store := &appendStore{}
	if _, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), request); err != nil {
		t.Fatalf("AppendAuditRecord: %v", err)
	}
	if len(store.records) != 1 || store.records[0].UpstreamInvocation != req.UpstreamAttempted {
		t.Fatalf("stored records = %#v", store.records)
	}
}

func TestAppendAuditRecordRejectsAllowWithoutUpstreamAttempt(t *testing.T) {
	request := validAppendRequest()
	request.Record.UpstreamInvocation = api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED
	_, err := NewAuditServer(bff.AuditService{}, &appendStore{}).AppendAuditRecord(context.Background(), request)
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want InvalidArgument", status.Code(err))
	}
}

func TestAppendAuditRecordAcceptsUnsupportedWithoutCFDisposition(t *testing.T) {
	request := validAppendRequest()
	request.Record.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED
	request.Record.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_UNSUPPORTED
	request.Record.UpstreamInvocation = api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED
	request.Record.DegradationReason = "CF returned an unknown action"
	if _, err := NewAuditServer(bff.AuditService{}, &appendStore{}).AppendAuditRecord(context.Background(), request); err != nil {
		t.Fatalf("AppendAuditRecord: %v", err)
	}
}

func TestAppendAuditRecordRejectsMalformedFinalEvidence(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*api.AppendAuditRecordRequest)
	}{
		{
			name: "missing trace ID",
			mutate: func(request *api.AppendAuditRecordRequest) {
				request.Record.TraceId = ""
			},
		},
		{
			name: "degraded without reason",
			mutate: func(request *api.AppendAuditRecordRequest) {
				request.Record.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED
			},
		},
		{
			name: "nil submitted form",
			mutate: func(request *api.AppendAuditRecordRequest) {
				request.Record.SubmittedForm = nil
			},
		},
		{
			name: "unspecified outcome",
			mutate: func(request *api.AppendAuditRecordRequest) {
				request.Record.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &appendStore{}
			request := validAppendRequest()
			test.mutate(request)
			_, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), request)
			if status.Code(err) != codes.InvalidArgument {
				t.Fatalf("code = %s, want %s", status.Code(err), codes.InvalidArgument)
			}
			if len(store.records) != 0 {
				t.Fatalf("stored records = %d, want 0", len(store.records))
			}
		})
	}
}

func TestAppendAuditRecordAcceptsDegradedRecordWithoutDisposition(t *testing.T) {
	store := &appendStore{}
	request := validAppendRequest()
	request.Record.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED
	request.Record.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_DEGRADED
	request.Record.DegradationReason = "CF timeout"
	request.Record.UpstreamInvocation = api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED
	if _, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), request); err != nil {
		t.Fatalf("AppendAuditRecord: %v", err)
	}
	if len(store.records) != 1 || store.records[0].ReturnedDisposition != req.ActionUnspecified {
		t.Fatalf("records=%#v", store.records)
	}
}

func TestAppendAuditRecordRejectsDispositionOutcomeMismatch(t *testing.T) {
	store := &appendStore{}
	request := validAppendRequest()
	request.Record.ReturnedDisposition = api.DispositionAction_DISPOSITION_ACTION_BLOCK
	request.Record.AppliedOutcome = api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED
	request.Record.UpstreamInvocation = api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_NOT_CALLED
	if _, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), request); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s, want %s", status.Code(err), codes.InvalidArgument)
	}
}

func TestAppendAuditRecordAcceptsRedactionThatExpandsCapturedBody(t *testing.T) {
	store := &appendStore{}
	request := validAppendRequest()
	request.Record.SubmittedForm = &api.CapturedForm{Body: []byte("[REDACTED]"), Redacted: true, OriginalBodyBytes: 7}
	if _, err := NewAuditServer(bff.AuditService{}, store).AppendAuditRecord(context.Background(), request); err != nil {
		t.Fatalf("AppendAuditRecord: %v", err)
	}
}

func TestGetAuditRecordReturnsDeferredForms(t *testing.T) {
	stored := req.Record{ID: "audit", SubmittedForm: req.CapturedForm{}, ModifiedForm: &req.CapturedForm{Body: []byte("modified")}, InjectedForms: []req.CapturedForm{{Body: []byte("first")}, {Body: []byte("second")}}}
	server := NewAuditServer(bff.AuditService{Store: singleRecordReader{record: stored}}, nil)
	got, err := server.GetAuditRecord(context.Background(), &api.GetAuditRecordRequest{AuditRecordId: "audit"})
	if err != nil {
		t.Fatalf("GetAuditRecord: %v", err)
	}
	if string(got.GetModifiedForm().GetBody()) != "modified" || len(got.GetInjectedForms()) != 2 || string(got.GetInjectedForms()[1].GetBody()) != "second" {
		t.Fatalf("forms = %#v", got)
	}
}

func TestAuditGatewayDoesNotExposeAppendOverHTTP(t *testing.T) {
	store := &appendStore{}
	server := NewAuditServer(bff.AuditService{Store: singleRecordReader{}}, store)
	mux := runtime.NewServeMux()
	if err := api.RegisterAuditServiceHandlerServer(context.Background(), mux, server); err != nil {
		t.Fatal(err)
	}
	body, err := protojson.Marshal(validAppendRequest())
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/audit-records", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(response, request)
	if response.Code < http.StatusBadRequest {
		t.Fatalf("status = %d, want an HTTP rejection", response.Code)
	}
	if len(store.records) != 0 {
		t.Fatalf("HTTP gateway invoked append writer: %#v", store.records)
	}
}

type singleRecordReader struct{ record req.Record }

func (s singleRecordReader) Get(context.Context, string) (req.Record, error) { return s.record, nil }
func (singleRecordReader) List(context.Context, req.Query) (req.Page, error) { return req.Page{}, nil }
func (singleRecordReader) Filters(context.Context) (req.Filters, error)      { return req.Filters{}, nil }

func validAppendRequest() *api.AppendAuditRecordRequest {
	return &api.AppendAuditRecordRequest{Record: &api.AuditRecord{AuditRecordId: "c013e2dc-68ce-48ce-b85a-a23e91ac7e48", RecordedAt: timestamppb.New(time.Date(2026, time.September, 8, 12, 0, 0, 0, time.UTC)), TraceId: "f4e3d2c1b0a998877665544332211000", SubmittedForm: &api.CapturedForm{Body: []byte("body"), OriginalBodyBytes: 4}, ReturnedDisposition: api.DispositionAction_DISPOSITION_ACTION_ALLOW, AppliedOutcome: api.AppliedOutcome_APPLIED_OUTCOME_ALLOWED, UpstreamInvocation: api.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED}}
}

func TestHTTPActivityFiltersPassToRepository(t *testing.T) {
	store := &queryStore{}
	server := NewAuditServer(bff.AuditService{Store: store}, nil)
	mux := runtime.NewServeMux()
	if err := api.RegisterAuditServiceHandlerServer(context.Background(), mux, server); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"trace_id=trace&span_id=0123456789abcdef", "traceId=trace&spanId=0123456789abcdef"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-records?"+query, nil))
		if response.Code != http.StatusOK || store.query.TraceID != "trace" || store.query.SpanID != "0123456789abcdef" {
			t.Fatalf("status=%d query=%#v", response.Code, store.query)
		}
	}
}

func TestAuditDispositionHTTPSelection(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		want        req.Action
		status      int
	}{
		{"omitted", "", "", 200},
		{"legacy zero", "disposition=DISPOSITION_ACTION_UNSPECIFIED", "", 200},
		{"false", "unspecified_disposition_only=false", "", 200},
		{"unspecified", "unspecified_disposition_only=true", req.ActionUnspecified, 200},
		{"allow", "disposition=DISPOSITION_ACTION_ALLOW", req.ActionAllow, 200},
		{"block", "disposition=DISPOSITION_ACTION_BLOCK", req.ActionBlock, 200},
		{"conflict", "unspecified_disposition_only=true&disposition=DISPOSITION_ACTION_ALLOW", "", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &queryStore{}
			mux := runtime.NewServeMux()
			if err := api.RegisterAuditServiceHandlerServer(context.Background(), mux, NewAuditServer(bff.AuditService{Store: store}, nil)); err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-records?"+tc.query, nil))
			if response.Code != tc.status {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body, tc.status)
			}
			if store.query.Disposition != tc.want {
				t.Fatalf("disposition=%q, want %q", store.query.Disposition, tc.want)
			}
		})
	}
}

func TestAuditDispositionGRPCRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store := &queryStore{}
	listener := bufconn.Listen(1024 * 1024)
	server := gogrpc.NewServer()
	api.RegisterAuditServiceServer(server, NewAuditServer(bff.AuditService{Store: store}, nil))
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := gogrpc.NewClient("passthrough:///audit", gogrpc.WithTransportCredentials(insecure.NewCredentials()), gogrpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := api.NewAuditServiceClient(conn)
	for _, tc := range []struct {
		name    string
		request *api.ListAuditRecordsRequest
		want    req.Action
		code    codes.Code
	}{
		{"omitted", &api.ListAuditRecordsRequest{}, "", codes.OK},
		{"legacy zero", &api.ListAuditRecordsRequest{Disposition: api.DispositionAction_DISPOSITION_ACTION_UNSPECIFIED}, "", codes.OK},
		{"unspecified", &api.ListAuditRecordsRequest{UnspecifiedDispositionOnly: true}, req.ActionUnspecified, codes.OK},
		{"allow", &api.ListAuditRecordsRequest{Disposition: api.DispositionAction_DISPOSITION_ACTION_ALLOW}, req.ActionAllow, codes.OK},
		{"block", &api.ListAuditRecordsRequest{Disposition: api.DispositionAction_DISPOSITION_ACTION_BLOCK}, req.ActionBlock, codes.OK},
		{"conflict", &api.ListAuditRecordsRequest{UnspecifiedDispositionOnly: true, Disposition: api.DispositionAction_DISPOSITION_ACTION_BLOCK}, "", codes.InvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.ListAuditRecords(ctx, tc.request)
			if status.Code(err) != tc.code {
				t.Fatalf("error=%v, want code %v", err, tc.code)
			}
			if tc.code == codes.OK && store.query.Disposition != tc.want {
				t.Fatalf("disposition=%q, want %q", store.query.Disposition, tc.want)
			}
		})
	}
}

type flowStore struct {
	query   req.AuditFlowQuery
	err     error
	traceID string
}

func (s *flowStore) ListAuditFlows(_ context.Context, q req.AuditFlowQuery) (req.AuditFlowPage, error) {
	s.query = q
	return req.AuditFlowPage{Total: 3, NextOffset: q.Offset + q.PageSize, Flows: []req.AuditFlowSummary{{TraceID: "historical-id", FirstRecordedAt: time.Unix(1, 0), LastRecordedAt: time.Unix(2, 0), RecordCount: 2, SpanCount: 1, SourceAgentIDs: []string{"executor", "planner"}, DestinationAgentIDs: []string{"executor", "tool"}, Outcomes: req.AuditFlowOutcomeCounts{Blocked: 2}}}}, s.err
}
func (s *flowStore) GetAuditFlow(_ context.Context, id string) (req.AuditFlowDetail, error) {
	s.traceID = id
	return req.AuditFlowDetail{}, s.err
}
func (s *flowStore) AuditFlowFilters(_ context.Context, q req.AuditFlowQuery) (req.AuditFlowFilters, error) {
	s.query = q
	return req.AuditFlowFilters{}, s.err
}
func (s *flowStore) ListAuditFlowRecords(_ context.Context, id string, size, offset int) (req.Page, error) {
	s.traceID = id
	s.query = req.AuditFlowQuery{PageSize: size, Offset: offset}
	return req.Page{}, s.err
}

func TestHTTPGatewayPreservesOpaqueFlowIDs(t *testing.T) {
	store := &flowStore{}
	gateway := NewHTTPGateway()
	if err := api.RegisterAuditFlowServiceHandlerServer(context.Background(), gateway.ServeMux, NewAuditFlowServer(bff.AuditFlowService{Store: store})); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a/b", "a%2Fb", "50%", "a?b#c", "plus+id", "unicode-α", " leading trailing ", "literal//empty", "a:b"} {
		for _, suffix := range []string{"/detail", "/audit-records"} {
			r := httptest.NewRequest(http.MethodGet, "/v1/audit-flows/"+url.PathEscape(id)+suffix, nil)
			originalRawPath := r.URL.RawPath
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, r)
			if response.Code != 200 || store.traceID != id || r.URL.RawPath != originalRawPath {
				t.Fatalf("id=%q suffix=%q HTTP=%d captured=%q body=%s", id, suffix, response.Code, store.traceID, response.Body)
			}
		}
	}
}

func TestAuditFlowValidationBeforeStore(t *testing.T) {
	server := NewAuditFlowServer(bff.AuditFlowService{}) // Invalid calls must not reach a store.
	for _, in := range []*api.ListAuditFlowsRequest{
		{PageSize: -1}, {PageSize: 101}, {PageToken: "-1"}, {PageToken: "bad"},
		{Selection: &api.AuditFlowSelection{Outcome: api.AppliedOutcome(999)}},
		{Selection: &api.AuditFlowSelection{Disposition: api.DispositionAction(999)}},
		{Selection: &api.AuditFlowSelection{UnspecifiedOutcomeOnly: true, Outcome: api.AppliedOutcome_APPLIED_OUTCOME_BLOCKED}},
		{Selection: &api.AuditFlowSelection{UnspecifiedDispositionOnly: true, Disposition: api.DispositionAction_DISPOSITION_ACTION_ALLOW}},
	} {
		if _, err := server.ListAuditFlows(context.Background(), in); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("request=%+v error=%v", in, err)
		}
	}
	if _, err := server.GetAuditFlowDetail(context.Background(), &api.GetAuditFlowDetailRequest{TraceId: "  "}); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	if _, err := server.ListAuditFlowRecords(context.Background(), &api.ListAuditFlowRecordsRequest{TraceId: "old-id", PageToken: "-1"}); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
}

func TestAuditFlowPaginationAndUnspecifiedSelectors(t *testing.T) {
	store := &flowStore{}
	server := NewAuditFlowServer(bff.AuditFlowService{Store: store})
	out, err := server.ListAuditFlows(context.Background(), &api.ListAuditFlowsRequest{PageSize: 1, PageToken: "2", Selection: &api.AuditFlowSelection{UnspecifiedOutcomeOnly: true, UnspecifiedDispositionOnly: true}})
	if err != nil || store.query.Offset != 2 || store.query.PageSize != 1 || store.query.Outcome != req.OutcomeUnspecified || store.query.Disposition != req.ActionUnspecified || out.NextPageToken != "3" || out.TotalSize != 3 || out.Flows[0].Outcomes.Blocked != 2 {
		t.Fatalf("query=%+v out=%+v error=%v", store.query, out, err)
	}
	if _, err := server.ListAuditFlows(context.Background(), &api.ListAuditFlowsRequest{}); err != nil || store.query.PageSize != 10 || store.query.Outcome != "" || store.query.Disposition != "" {
		t.Fatalf("defaults query=%+v error=%v", store.query, err)
	}
	if _, err := server.ListAuditFlowRecords(context.Background(), &api.ListAuditFlowRecordsRequest{TraceId: "legacy-id"}); err != nil || store.query.PageSize != 10 {
		t.Fatal(err)
	}
}

func TestAuditFlowReadErrorsDoNotLeakDatabaseDetails(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code codes.Code
	}{{req.ErrNotFound, codes.NotFound}, {errors.New("secret SQL connection details"), codes.Internal}} {
		server := NewAuditFlowServer(bff.AuditFlowService{Store: &flowStore{err: tc.err}})
		_, err := server.GetAuditFlowDetail(context.Background(), &api.GetAuditFlowDetailRequest{TraceId: "historical-id"})
		if status.Code(err) != tc.code || strings.Contains(err.Error(), "secret") {
			t.Fatalf("error=%v", err)
		}
	}
}

func TestAuditFlowHTTPExposesEndpointRoles(t *testing.T) {
	gateway := NewHTTPGateway()
	if err := api.RegisterAuditFlowServiceHandlerServer(context.Background(), gateway.ServeMux, NewAuditFlowServer(bff.AuditFlowService{Store: &flowStore{}})); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/audit-flows", nil))
	var body struct {
		Flows []struct {
			SourceAgentIDs      []string `json:"sourceAgentIds"`
			DestinationAgentIDs []string `json:"destinationAgentIds"`
		} `json:"flows"`
	}
	if response.Code != 200 {
		t.Fatalf("HTTP %d: %s", response.Code, response.Body)
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Flows) != 1 || strings.Join(body.Flows[0].SourceAgentIDs, ",") != "executor,planner" || strings.Join(body.Flows[0].DestinationAgentIDs, ",") != "executor,tool" {
		t.Fatalf("endpoint roles: %s", response.Body)
	}
}

func TestAppendPreservesCFErrorClassification(t *testing.T) {
	for _, code := range []codes.Code{codes.InvalidArgument, codes.Unimplemented, codes.FailedPrecondition, codes.Unavailable, codes.PermissionDenied, codes.Unauthenticated, codes.Unknown} {
		server := NewAuditServer(bff.AuditService{}, failingStore{err: status.Error(code, "CF append")})
		if _, err := server.AppendAuditRecord(context.Background(), validAppendRequest()); status.Code(err) != code {
			t.Errorf("%s became %s", code, status.Code(err))
		}
	}
}
