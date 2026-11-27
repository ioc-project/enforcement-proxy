// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activity_test

import (
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/proto"
)

func TestResponsePublicationExportsExactInputWithFreshReferenceThroughOTLPLogs(t *testing.T) {
	var got *logs.ExportLogsServiceRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-protobuf")
		if r.URL.Path == "/v1/logs" {
			b, _ := io.ReadAll(r.Body)
			got = new(logs.ExportLogsServiceRequest)
			if err := proto.Unmarshal(b, got); err != nil {
				t.Error(err)
			}
		}
	}))
	defer server.Close()
	p, err := activity.New(activity.Config{Endpoint: server.URL + "/v1/traces", AllowInsecure: true, ServiceName: "noa-trip-planner-mas", MaxConcurrent: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	body := []byte(`{"result":{"parts":[{"kind":"text","text":"private result"}]}}`)
	ref, err := p.Publish(context.Background(), activity.Snapshot{Body: body, MASID: "mas", Source: "specialist", Destination: "moderator", ResponseDelivery: true, SessionID: "original-session"}, "00-0123456789abcdef0123456789abcdef-1111111111111111-01")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("response evidence never reached the existing SCOPE log pipeline")
	}
	log := got.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	attrs := map[string]string{}
	for _, a := range log.Attributes {
		attrs[a.Key] = a.Value.GetStringValue()
	}
	if hex.EncodeToString(log.TraceId) != ref.TraceID || hex.EncodeToString(log.SpanId) != ref.SpanID || ref.SpanID == "1111111111111111" {
		t.Fatal("response reused request evidence or lost correlation")
	}
	if attrs["tool.input"] != string(body) || attrs["session.id"] != "original-session" || attrs["event.name"] != "tool.started" || len(attrs["event.id"]) != 64 || attrs["ioc.activity.producer"] != "envoy_boundary" {
		t.Fatalf("invalid response evidence: %v", attrs)
	}
}

func TestResponsePublicationRejectsFailedOrPartialLogExport(t *testing.T) {
	for _, mode := range []string{"unavailable", "partial", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/x-protobuf")
				if r.URL.Path != "/v1/logs" {
					return
				}
				switch mode {
				case "unavailable":
					w.WriteHeader(http.StatusServiceUnavailable)
				case "partial":
					raw, _ := proto.Marshal(&logs.ExportLogsServiceResponse{PartialSuccess: &logs.ExportLogsPartialSuccess{RejectedLogRecords: 1}})
					w.Write(raw)
				case "invalid":
					w.Write([]byte("invalid protobuf"))
				}
			}))
			defer server.Close()
			p, err := activity.New(activity.Config{Endpoint: server.URL + "/v1/traces", AllowInsecure: true, ServiceName: "noa-trip-planner-mas", MaxConcurrent: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			ref, err := p.Publish(context.Background(), activity.Snapshot{Body: []byte(`{"result":"held"}`), MASID: "mas", Source: "specialist", Destination: "moderator", ResponseDelivery: true}, "")
			if err == nil || ref.SpanID == "" {
				t.Fatalf("invalid log export accepted or lost attempted reference: %v", err)
			}
		})
	}
}
