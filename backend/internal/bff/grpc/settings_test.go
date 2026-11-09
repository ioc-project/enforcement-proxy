// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/bff"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	pg "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request/postgres"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/settings"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type timedOutDatabase struct{ appendStore }

func (*timedOutDatabase) Prepare(context.Context) error {
	return fmt.Errorf("%w: %w", req.ErrStorageUnavailable, context.DeadlineExceeded)
}

func TestDatabaseTimeoutIsUnavailableWhileCallerIsStillActive(t *testing.T) {
	store, err := settings.New(context.Background(), 4, &timedOutDatabase{}, successfulAuditClient{})
	if err != nil {
		t.Fatal(err)
	}
	mode := api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_INTERNAL
	server := NewSettingsServer(store)
	if _, err := server.UpdateSettings(context.Background(), &api.UpdateSettingsRequest{AuditPersistenceMode: &mode}); status.Code(err) != codes.Unavailable {
		t.Fatalf("server-imposed DB timeout: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := server.UpdateSettings(ctx, &api.UpdateSettingsRequest{AuditPersistenceMode: &mode}); status.Code(err) != codes.Canceled {
		t.Fatalf("caller cancellation: %v", err)
	}
	if store.Mode() != 4 {
		t.Fatal("failed activation changed mode")
	}
}

func TestSettingsWithoutDatabaseKeepServingAfterFailedInternalActivation(t *testing.T) {
	t.Setenv("DB_HOST", "")
	repository := pg.NewLazyRepository()
	defer repository.Close()
	store, err := settings.New(context.Background(), 4, repository, successfulAuditClient{})
	if err != nil {
		t.Fatal(err)
	}
	mux := NewHTTPGateway()
	if err := api.RegisterSettingsServiceHandlerServer(context.Background(), mux.ServeMux, NewSettingsServer(store)); err != nil {
		t.Fatal(err)
	}
	if err := api.RegisterAuditServiceHandlerServer(context.Background(), mux.ServeMux, NewAuditServer(bff.AuditService{Store: repository}, store)); err != nil {
		t.Fatal(err)
	}
	if err := api.RegisterMetricsServiceHandlerServer(context.Background(), mux.ServeMux, NewMetricsServer(bff.MetricsService{Store: repository})); err != nil {
		t.Fatal(err)
	}
	if err := api.RegisterAuditFlowServiceHandlerServer(context.Background(), mux.ServeMux, NewAuditFlowServer(bff.AuditFlowService{Store: repository})); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/v1/audit-records", "/v1/metrics", "/v1/audit-flows"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		if response.Code != 503 {
			t.Fatalf("history %s without database: %d %s", target, response.Code, response.Body.String())
		}
	}
	for _, mode := range []string{"AUDIT_PERSISTENCE_MODE_INTERNAL", "AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodPatch, "/v1/settings", strings.NewReader(`{"auditPersistenceMode":"`+mode+`"}`)))
		if response.Code != 503 || store.Mode() != 4 {
			t.Fatalf("failed activation: %d %s; mode %v", response.Code, response.Body.String(), store.Mode())
		}
	}
	mode := api.AuditPersistenceMode_AUDIT_PERSISTENCE_MODE_CFN
	if _, err := NewSettingsServer(store).UpdateSettings(context.Background(), &api.UpdateSettingsRequest{AuditPersistenceMode: &mode}); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/settings", nil))
	if response.Code != 200 || !strings.Contains(response.Body.String(), "AUDIT_PERSISTENCE_MODE_CFN") {
		t.Fatalf("settings without database: %d %s", response.Code, response.Body.String())
	}
}

func TestSettingsRPCValidation(t *testing.T) {
	store, err := settings.New(context.Background(), 1, &appendStore{}, successfulAuditClient{})
	if err != nil {
		t.Fatal(err)
	}
	server := NewSettingsServer(store)
	for _, mode := range []api.AuditPersistenceMode{1, 2, 3, 4} {
		out, err := server.UpdateSettings(context.Background(), &api.UpdateSettingsRequest{AuditPersistenceMode: &mode})
		if err != nil || out.GetSettings().GetAuditPersistenceMode() != mode {
			t.Fatalf("update %v: %v, %v", mode, out, err)
		}
	}
	for _, mode := range []api.AuditPersistenceMode{0, -1, 99} {
		_, err := server.UpdateSettings(context.Background(), &api.UpdateSettingsRequest{AuditPersistenceMode: &mode})
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("invalid mode %v: %v", mode, err)
		}
	}
	for _, request := range []*api.UpdateSettingsRequest{nil, {}} {
		_, err := server.UpdateSettings(context.Background(), request)
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("missing mode: %v", err)
		}
	}
	out, err := server.GetSettings(context.Background(), &api.GetSettingsRequest{})
	if err != nil || out.GetSettings().GetAuditPersistenceMode() != 4 {
		t.Fatalf("invalid updates changed state: %v, %v", out, err)
	}
}

type successfulAuditClient struct{}

func (successfulAuditClient) AppendAuditRecord(context.Context, req.Record) error { return nil }

func TestSettingsHTTPGatewayChangesAuditRouting(t *testing.T) {
	writer := &appendStore{}
	store, err := settings.New(context.Background(), 1, writer, successfulAuditClient{})
	if err != nil {
		t.Fatal(err)
	}
	server := NewSettingsServer(store)
	mux := NewHTTPGateway()
	if err := api.RegisterSettingsServiceHandlerServer(context.Background(), mux.ServeMux, server); err != nil {
		t.Fatal(err)
	}
	audit := NewAuditServer(bff.AuditService{}, store)
	for _, tt := range []struct {
		mode       string
		wantStored int
	}{
		{"AUDIT_PERSISTENCE_MODE_NONE", 0},
		{"AUDIT_PERSISTENCE_MODE_CFN", 0},
		{"AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN", 1},
		{"AUDIT_PERSISTENCE_MODE_INTERNAL", 2},
	} {
		request := httptest.NewRequest(http.MethodPatch, "/v1/settings", strings.NewReader(`{"auditPersistenceMode":"`+tt.mode+`"}`))
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatalf("update %s: %d %s", tt.mode, response.Code, response.Body.String())
		}
		read := httptest.NewRecorder()
		mux.ServeHTTP(read, httptest.NewRequest(http.MethodGet, "/v1/settings", nil))
		if read.Code != 200 || !strings.Contains(read.Body.String(), tt.mode) {
			t.Fatalf("get: %d %s", read.Code, read.Body.String())
		}
		appendResponse, err := audit.AppendAuditRecord(context.Background(), validAppendRequest())
		if err != nil || appendResponse.GetAuditRecordId() != validAppendRequest().Record.AuditRecordId {
			t.Fatalf("append: %v, %v", appendResponse, err)
		}
		if len(writer.records) != tt.wantStored {
			t.Fatalf("mode %s stored %d records, want %d", tt.mode, len(writer.records), tt.wantStored)
		}
	}
	// Disabled writes still validate canonical evidence before suppression.
	if err := store.Update(context.Background(), 4); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.AppendAuditRecord(context.Background(), &api.AppendAuditRecordRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid suppressed record: %v", err)
	}
	for _, tt := range []struct {
		body string
		want int
	}{
		{`{}`, 400},
		{`{"auditPersistenceMode":null}`, 400},
		{`{"auditPersistenceMode":"AUDIT_PERSISTENCE_MODE_UNSPECIFIED"}`, 400},
		{`{"auditPersistenceMode":99}`, 400},
		{`{"auditPersistenceMode":"UNKNOWN"}`, 400},
	} {
		request := httptest.NewRequest(http.MethodPatch, "/v1/settings", strings.NewReader(tt.body))
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != tt.want || store.Mode() != 4 {
			t.Fatalf("request %s: %d %s; mode %v", tt.body, response.Code, response.Body.String(), store.Mode())
		}
	}
}
