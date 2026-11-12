// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package application_test

import (
	"context"
	"encoding/json"
	cf "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/fixtures/composedfixture/internal/application"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCFNAppendReceiptAndFixtureReadback(t *testing.T) {
	f := application.NewFixture()
	id := uuid.NewString()
	record := &cf.AuditRecord{AuditRecordId: id, RecordedAt: timestamppb.New(time.Now()), TraceId: "trace", ReturnedDisposition: cf.DispositionAction_DISPOSITION_ACTION_ALLOW, AppliedOutcome: cf.AppliedOutcome_APPLIED_OUTCOME_ALLOWED, UpstreamInvocation: cf.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED, SubmittedForm: &cf.CapturedForm{}}
	receipt, err := f.AppendAuditRecord(context.Background(), &cf.AppendAuditRecordRequest{Record: record})
	if err != nil || receipt.GetAuditRecordId() != id {
		t.Fatalf("receipt=%v err=%v", receipt, err)
	}
	record.AuditRecordId = "modified"
	w := httptest.NewRecorder()
	f.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/audit-records", nil))
	var body struct {
		Records []map[string]any `json:"records"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Records) != 1 || body.Records[0]["auditRecordId"] != id {
		t.Fatalf("readback=%s err=%v", w.Body, err)
	}
}

func TestAuditOutageDoesNotAffectDisposition(t *testing.T) {
	f := application.NewFixture()
	set := func(available string) {
		t.Helper()
		w := httptest.NewRecorder()
		f.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/test/audit-availability", strings.NewReader(`{"available":`+available+`}`)))
		if w.Code != 200 {
			t.Fatalf("availability control: %d %s", w.Code, w.Body)
		}
	}
	set("false")
	record := &cf.AuditRecord{AuditRecordId: uuid.NewString(), RecordedAt: timestamppb.New(time.Now()), TraceId: "trace", ReturnedDisposition: cf.DispositionAction_DISPOSITION_ACTION_ALLOW, AppliedOutcome: cf.AppliedOutcome_APPLIED_OUTCOME_ALLOWED, UpstreamInvocation: cf.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_COMPLETED, SubmittedForm: &cf.CapturedForm{}}
	if _, err := f.AppendAuditRecord(context.Background(), &cf.AppendAuditRecordRequest{Record: record}); status.Code(err) != codes.Unavailable {
		t.Fatalf("append during outage: %v", err)
	}
	disposition, err := f.GetDisposition(context.Background(), &cf.GetDispositionRequest{Payload: &cf.GetDispositionPayload{MasId: "fixture-mas", SourceAgentId: "fixture-source", DestinationAgentId: "inbound-allow", TraceId: "trace"}})
	if err != nil || disposition.GetAction() != cf.GetDispositionResponse_ACTION_ALLOW {
		t.Fatalf("disposition during audit outage: %v %v", disposition, err)
	}
	set("true")
	if _, err := f.AppendAuditRecord(context.Background(), &cf.AppendAuditRecordRequest{Record: record}); err != nil {
		t.Fatal(err)
	}
}
