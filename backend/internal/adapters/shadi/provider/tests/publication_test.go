// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package provider_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider"
	collector "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/proto"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderPublishesExactHeldRequestWithFreshReferences(t *testing.T) {
	body := []byte(`{"model":"local-fixture","messages":[{"role":"user","content":"sensitive"}]}`)
	seen := map[string]bool{}
	publisher := provider.NewPublisher(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "http://otel-collector:4318/v1/logs" || r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-protobuf" {
			t.Fatal("unexpected publication route")
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var packet collector.ExportLogsServiceRequest
		if err := proto.Unmarshal(raw, &packet); err != nil {
			t.Fatal(err)
		}
		record := packet.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
		attrs := map[string]string{}
		for _, a := range record.Attributes {
			attrs[a.Key] = a.Value.GetStringValue()
		}
		eventID, err := hex.DecodeString(attrs["event.id"])
		if err != nil || len(eventID) != sha256.Size {
			t.Fatal("event ID must be a SHA-256 digest")
		}
		digest := sha256.Sum256(body)
		if attrs["llm.name"] != "local-fixture" || attrs["operation.name"] != "chat" || attrs["llm.input"] != string(body) || attrs["application_id"] != "mas" || attrs["agent.name"] != "source" || attrs["ioc.destination.id"] != "destination" || attrs["ioc.activity.sha256"] != hex.EncodeToString(digest[:]) || attrs["event.name"] != "llm.started" {
			t.Fatal("publication lost held content or trusted identity")
		}
		if attrs["span.id"] != hex.EncodeToString(record.SpanId) || attrs["span.id"] == strings.Repeat("2", 16) || seen[attrs["span.id"]] {
			t.Fatal("reused application or prior authorization span")
		}
		seen[attrs["span.id"]] = true
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(nil)), Header: make(http.Header)}, nil
	}))
	defer publisher.Close()
	for i := 0; i < 2; i++ {
		ref, err := publisher.Publish(context.Background(), activity.Snapshot{MASID: "mas", Source: "source", Destination: "destination", Body: body}, parent)
		if err != nil || !seen[ref.SpanID] {
			t.Fatalf("publication failed: %v", err)
		}
	}
}
func TestProviderPublicationRejectionFailsClosed(t *testing.T) {
	for _, reply := range []struct {
		name   string
		status int
		body   []byte
	}{
		{"HTTP error", 500, nil}, {"malformed", 200, []byte("bad")},
		{"partial", 200, []byte{0x0a, 0x02, 0x08, 0x01}},
	} {
		t.Run(reply.name, func(t *testing.T) {
			p := provider.NewPublisher(roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: reply.status, Body: io.NopCloser(bytes.NewReader(reply.body))}, nil
			}))
			defer p.Close()
			_, err := p.Publish(context.Background(), activity.Snapshot{MASID: "mas", Source: "source", Destination: "destination", Body: []byte(`{"model":"local-fixture"}`)}, parent)
			if err == nil {
				t.Fatal("rejected export accepted")
			}
		})
	}
}
