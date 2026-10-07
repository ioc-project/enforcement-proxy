package oxp

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestLookupSeparatesActivitiesAndRejectsWrongTrace(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/"+trace+"/spans" && r.URL.Path != "/api/v1/sessions/1123456789abcdef0123456789abcdef/spans" {
			t.Errorf("path: %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []map[string]any{
			{"span_id": "1111111111111111", "session_id": trace, "span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "safe", "demo.activity.message": `{"parts":[{"text":"safe"}]}`}},
			{"span_id": "2222222222222222", "session_id": trace, "span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "risky", "demo.activity.message": `{"parts":[{"text":"risky"}]}`}},
		}})
	}))
	defer server.Close()
	client := Client{APIURL: server.URL, HTTP: server.Client()}
	for _, tc := range []struct{ span, text string }{{"1111111111111111", "safe"}, {"2222222222222222", "risky"}} {
		activity, err := client.Lookup(context.Background(), Reference{TraceID: trace, SpanID: tc.span, MASID: "mas", Source: "src", Destination: "dst"})
		if err != nil || activity.Text != tc.text {
			t.Fatalf("activity=%+v err=%v", activity, err)
		}
	}
	if _, err := client.Lookup(context.Background(), Reference{TraceID: "1123456789abcdef0123456789abcdef", SpanID: "1111111111111111", MASID: "mas", Source: "src", Destination: "dst"}); err == nil {
		t.Fatal("accepted wrong trace")
	}
	if _, err := client.Lookup(context.Background(), Reference{TraceID: trace, SpanID: "1111111111111111", MASID: "mas", Source: "src", Destination: "other"}); err == nil {
		t.Fatal("accepted wrong destination")
	}
}

func TestPublishExportsActualProposedActivity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" || r.Method != "POST" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		var payload collectortrace.ExportTraceServiceRequest
		body, _ := io.ReadAll(r.Body)
		if err := proto.Unmarshal(body, &payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(payload.ResourceSpans) != 1 || len(payload.ResourceSpans[0].ScopeSpans) != 1 || len(payload.ResourceSpans[0].ScopeSpans[0].Spans) != 1 {
			t.Errorf("unexpected export shape: %v", &payload)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		span := payload.ResourceSpans[0].ScopeSpans[0].Spans[0]
		if hex.EncodeToString(span.TraceId) != "0123456789abcdef0123456789abcdef" || len(span.SpanId) != 8 || hex.EncodeToString(span.SpanId) == "1111111111111111" || hex.EncodeToString(span.ParentSpanId) != "1111111111111111" {
			t.Errorf("SDK span = %v", span)
		}
		attrs := map[string]string{}
		for _, a := range span.Attributes {
			attrs[a.Key] = a.Value.GetStringValue()
		}
		if attrs["demo.activity.text"] != "actual prompt" || attrs["demo.activity.message"] != `{"parts":[{"text":"actual prompt"}]}` || attrs["demo.activity.phase"] != "proposed" {
			t.Errorf("attrs=%v", attrs)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()
	client := Client{OTLPURL: server.URL, HTTP: server.Client()}
	proposal, err := client.Begin(context.Background(), Reference{MASID: "mas", Source: "src", Destination: "dst"}, "00-0123456789abcdef0123456789abcdef-1111111111111111-01")
	if err != nil {
		t.Fatal(err)
	}
	defer proposal.Close()
	err = proposal.Publish(context.Background(), "actual prompt", json.RawMessage(`{"parts":[{"text":"actual prompt"}]}`))
	if err != nil {
		t.Fatal(err)
	}
}

func TestLookupRejectsMissingOrInvalidMessage(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	for _, message := range []string{"", "not json"} {
		t.Run(message, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"spans": []map[string]any{
					{"span_id": "1111111111111111", "session_id": trace, "span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "safe", "demo.activity.message": message}},
				}})
			}))
			defer server.Close()
			client := Client{APIURL: server.URL, HTTP: server.Client()}
			if _, err := client.Lookup(context.Background(), Reference{TraceID: trace, SpanID: "1111111111111111", MASID: "mas", Source: "src", Destination: "dst"}); err == nil {
				t.Fatal("accepted incomplete proposed message")
			}
		})
	}
}
