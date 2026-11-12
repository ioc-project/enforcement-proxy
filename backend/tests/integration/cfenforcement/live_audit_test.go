// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"context"
	"encoding/json"
	cfenforcement "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// This opt-in test uses controlled records with a real CFN and its persisted
// read API. It does not qualify native sandboxes, CE decisions or application traffic.
func TestCFNMiddlewareAuditLive(t *testing.T) {
	if os.Getenv("TEST_CFN_AUDIT_LIVE") != "true" {
		t.Skip("requires explicit CFN audit live opt-in")
	}
	required := func(key string) string {
		t.Helper()
		v := os.Getenv(key)
		if v == "" {
			t.Fatalf("%s is required", key)
		}
		return v
	}
	address, base := required("TEST_CFN_AUDIT_ADDRESS"), required("TEST_CFN_AUDIT_HTTP_URL")
	c, err := cfenforcement.Dial(context.Background(), cfenforcement.Config{Address: address, AllowPlaintext: os.Getenv("TEST_CFN_AUDIT_ALLOW_PLAINTEXT") == "true", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	auth := controlledAuditRecord()
	auth.MASID = required("TEST_CFN_AUDIT_MAS_ID")
	auth.SourceAgentID = required("TEST_CFN_AUDIT_SOURCE_ID")
	auth.DestinationAgentID = required("TEST_CFN_AUDIT_DESTINATION_ID")
	auth.Protocol, auth.Route = "http", "/qualification"
	auth.ReturnedDisposition, auth.AppliedOutcome, auth.UpstreamInvocation = req.ActionAllow, req.OutcomeUnspecified, req.UpstreamUnspecified
	auth.SubmittedForm = req.CapturedForm{ContentType: "application/json", Body: []byte(`{"token":"[REDACTED]"}`), OriginalBodyBytes: 40, Redacted: true}
	auth.BoundaryEvidence = map[string]string{"qualification": "controlled-live-ingestion-not-native-traffic"}
	auth.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: "controlled-live-request", GatewayID: "controlled-live-gateway", SandboxID: "controlled-live-sandbox", Method: "POST", Scheme: "http", Host: "qualification.invalid", Path: "/qualification", Port: 80}, LatencyMs: 7}
	response := auth
	response.ID = uuid.NewString()
	response.ReturnedDisposition = req.ActionUnspecified
	response.SubmittedForm = req.CapturedForm{}
	response.MiddlewareAuthorization = nil
	response.MiddlewareResponseObservation = &req.MiddlewareResponseObservation{Context: auth.MiddlewareAuthorization.Context, AuthorizationRecordID: auth.ID, StartedAt: auth.RecordedAt, CompletedAt: auth.RecordedAt.Add(time.Second), LatencyMs: 1000, StatusCode: 200, Terminal: "MIDDLEWARE_SESSION_END_REASON_NORMAL", BodyObserved: true, StreamComplete: true, ResponseForm: &req.CapturedForm{ContentType: "text/plain", Body: []byte("controlled response"), OriginalBodyBytes: 30, Truncated: true}}
	rejected := auth
	rejected.ID = uuid.NewString()
	rejected.TraceID, rejected.SpanID, rejected.DestinationAgentID = "", "", ""
	rejected.ReturnedDisposition, rejected.DegradationReason = req.ActionUnspecified, "local_validation"
	rejected.MiddlewareAuthorization = &req.MiddlewareAuthorization{}
	blocked := auth
	blocked.ID = uuid.NewString()
	blocked.ReturnedDisposition = req.ActionBlock
	records := []req.Record{auth, response, rejected, blocked}
	expected := map[string]*api.AuditRecord{}
	for _, r := range records {
		if err := c.(cfenforcement.AuditClient).AppendAuditRecord(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		expected[r.ID] = auditcodec.ToProto(r)
	}
	// An identical retry must return the same committed receipt and retain one row.
	if err := c.(cfenforcement.AuditClient).AppendAuditRecord(context.Background(), auth); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for {
		response, err := client.Get(strings.TrimRight(base, "/") + "/api/internal/mgmt/audit?resource_type=ENFORCEMENT_PROXY&page=0&pageSize=100")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("CFN readback status %d: %v", response.StatusCode, err)
		}
		var page struct {
			Data []struct {
				Source       string          `json:"source"`
				ResourceType string          `json:"resource_type"`
				Record       json.RawMessage `json:"audit_information"`
			} `json:"data"`
		}
		if err = json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, row := range page.Data {
			r := new(api.AuditRecord)
			if err = protojson.Unmarshal(row.Record, r); err != nil {
				t.Fatal(err)
			}
			want, selected := expected[r.GetAuditRecordId()]
			if !selected {
				continue
			}
			if found[r.AuditRecordId] || row.Source != "PROXY" || row.ResourceType != "ENFORCEMENT_PROXY" || !proto.Equal(r, want) {
				t.Fatalf("CFN changed or duplicated selected record %s", r.AuditRecordId)
			}
			found[r.AuditRecordId] = true
		}
		if len(found) == len(expected) {
			ids := make([]string, 0, len(found))
			for id := range found {
				ids = append(ids, id)
			}
			evidence := map[string]any{"passed": true, "scope": "controlled CFN append/readback; not native OpenShell execution", "audit_record_ids": ids, "identical_retry": true}
			if path := os.Getenv("TEST_CFN_AUDIT_EVIDENCE"); path != "" {
				data, _ := json.MarshalIndent(evidence, "", "  ")
				if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("CFN committed and independently returned %d unchanged middleware records", len(found))
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("CFN readback found %d/%d selected records", len(found), len(expected))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func controlledAuditRecord() req.Record {
	return req.Record{ID: uuid.NewString(), RecordedAt: time.Now().UTC(), MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", Protocol: "http", Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}, BoundaryEvidence: map[string]string{"publisher": "proxy"}, SubmittedForm: req.CapturedForm{ContentType: "text/plain", Body: []byte{0, 1, 2}, OriginalBodyBytes: 3}, ReturnedDisposition: req.ActionBlock, AppliedOutcome: req.OutcomeBlocked, UpstreamInvocation: req.UpstreamNotCalled}
}
