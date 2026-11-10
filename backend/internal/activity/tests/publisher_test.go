// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activity_test

import (
	"context"
	"encoding/hex"
	"errors"
	activity "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestPublisherExportsCompletedChildAndExactBody(t *testing.T) {
	t.Setenv("OTEL_SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT", "4")
	t.Setenv("OTEL_SPAN_ATTRIBUTE_COUNT_LIMIT", "2")
	received := make(chan *collector.ExportTraceServiceRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		message := &collector.ExportTraceServiceRequest{}
		if err := proto.Unmarshal(raw, message); err != nil {
			t.Error(err)
		}
		received <- message
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()
	publisher, err := activity.New(activity.Config{Endpoint: server.URL + "/v1/traces", AllowInsecure: true, ServiceName: "ioc-enforcement", MaxConcurrent: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	body := []byte(`{"message":"exact input"}`)
	ref, err := publisher.Publish(context.Background(), activity.Snapshot{Body: body, MASID: "mas", Source: "source", Destination: "destination", Method: "POST", Path: "/ask", Cluster: "peer", ContentType: "application/json"}, "00-0123456789abcdef0123456789abcdef-2222222222222222-00")
	if err != nil {
		t.Fatal(err)
	}
	message := <-received
	span := message.ResourceSpans[0].ScopeSpans[0].Spans[0]
	if ref.TraceID != "0123456789abcdef0123456789abcdef" || ref.SpanID == "2222222222222222" || hex.EncodeToString(span.SpanId) != ref.SpanID || span.EndTimeUnixNano == 0 || hex.EncodeToString(span.ParentSpanId) != "2222222222222222" {
		t.Fatalf("wrong activity reference: %+v span=%v", ref, span)
	}
	attrs := map[string]string{}
	for _, attr := range span.Attributes {
		attrs[attr.Key] = attr.Value.GetStringValue()
	}
	if attrs["demo.activity.message"] != string(body) || attrs["demo.mas_id"] != "mas" || attrs["demo.destination_agent_id"] != "destination" || attrs["ioc.http.path"] != "/ask" {
		t.Fatalf("wrong frozen input: %v", attrs)
	}
	if attrs["ioc.activity.schema"] != "ioc.proposed_activity.v1" {
		t.Fatal("missing evidence schema")
	}
}

func TestPublisherRejectsPartialAcceptanceAndClassifiesOutage(t *testing.T) {
	for _, tc := range []struct {
		name      string
		code      int
		response  *collector.ExportTraceServiceResponse
		available bool
	}{
		{"partial", 200, &collector.ExportTraceServiceResponse{PartialSuccess: &collector.ExportTracePartialSuccess{RejectedSpans: 1, ErrorMessage: "rejected"}}, false},
		{"unauthorized", 403, nil, false}, {"outage", 503, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/x-protobuf")
				w.WriteHeader(tc.code)
				if tc.response != nil {
					raw, _ := proto.Marshal(tc.response)
					_, _ = w.Write(raw)
				}
			}))
			defer server.Close()
			p, err := activity.New(activity.Config{Endpoint: server.URL + "/v1/traces", AllowInsecure: true, ServiceName: "boundary", MaxConcurrent: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			ref, err := p.Publish(ctx, activity.Snapshot{Body: []byte(`{}`), MASID: "m", Source: "s", Destination: "d"}, "")
			if err == nil || ref.SpanID == "" || errors.Is(err, activity.ErrUnavailable) != tc.available {
				t.Fatalf("reference=%+v error=%v", ref, err)
			}
		})
	}
}

func TestPublisherRejectsInvalidScopeAndInsecureDefault(t *testing.T) {
	if _, err := activity.New(activity.Config{Endpoint: "http://collector/v1/traces", ServiceName: "boundary", MaxConcurrent: 1}); err == nil {
		t.Fatal("plaintext accepted without explicit opt-in")
	}
	p, err := activity.New(activity.Config{Endpoint: "https://collector/v1/traces", ServiceName: "boundary", MaxConcurrent: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err = p.Publish(context.Background(), activity.Snapshot{}, ""); !errors.Is(err, activity.ErrInvalidEvidence) {
		t.Fatalf("invalid scope: %v", err)
	}
}

func TestClosedPublisherDoesNotHang(t *testing.T) {
	p, err := activity.New(activity.Config{Endpoint: "https://collector/v1/traces", ServiceName: "boundary", MaxConcurrent: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := p.Publish(context.Background(), activity.Snapshot{Body: []byte(`{}`), MASID: "m", Source: "s", Destination: "d"}, "")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("closed producer: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("closed producer hung waiting for a span that cannot complete")
	}
}

func TestTLSIdentityFailureIsNotAvailability(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	p, err := activity.New(activity.Config{Endpoint: server.URL + "/v1/traces", ServiceName: "boundary", MaxConcurrent: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = p.Publish(ctx, activity.Snapshot{Body: []byte(`{}`), MASID: "m", Source: "s", Destination: "d"}, "")
	if err == nil || errors.Is(err, activity.ErrUnavailable) || !errors.Is(err, activity.ErrInvalidEvidence) {
		t.Fatalf("TLS identity failure classified as outage: %v", err)
	}
}

func TestPublisherUsesCorrelationReferenceWithoutTransportCarrier(t *testing.T) {
	received := make(chan *collector.ExportTraceServiceRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		message := &collector.ExportTraceServiceRequest{}
		if err := proto.Unmarshal(raw, message); err != nil {
			t.Error(err)
		}
		received <- message
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()
	p, err := activity.New(activity.Config{Endpoint: server.URL + "/v1/traces", AllowInsecure: true, ServiceName: "boundary", MaxConcurrent: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	parent := activity.Reference{TraceID: "0123456789abcdef0123456789abcdef", SpanID: "2222222222222222"}
	ctx := activity.WithParentReference(context.Background(), parent)
	ref, err := p.Publish(ctx, activity.Snapshot{Body: []byte(`{}`), MASID: "mas", Source: "source", Destination: "destination"}, "")
	if err != nil {
		t.Fatal(err)
	}
	span := (<-received).ResourceSpans[0].ScopeSpans[0].Spans[0]
	if ref.TraceID != parent.TraceID || hex.EncodeToString(span.ParentSpanId) != parent.SpanID || span.Flags&1 != 1 {
		t.Fatalf("correlation-only parent not linked with independently sampled evidence: %+v %v", ref, span)
	}
}
