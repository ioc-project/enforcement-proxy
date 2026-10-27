package envoy

import (
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestActiveSpanBridgeCorrelatesWithoutInventingCarrier(t *testing.T) {
	for _, parent := range []string{"", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-00", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", "invalid"} {
		t.Run(parent, func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			cfg := Config{ActiveSpanBridge: true, Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 100}
			cfg.Routes.Routes[0].ActivityContext = "http"
			f := NewHTTPFilter(cfg, cb)
			defer f.OnDestroy()
			h := headers{":path": "/v1/chat", "x-ioc-active-trace-id": "0123456789abcdef0123456789abcdef", "x-ioc-active-span-id": "2222222222222222", "tracestate": "vendor=value"}
			if parent != "" {
				h["traceparent"] = parent
			}
			f.DecodeHeaders(h, true)
			select {
			case got := <-cb.result:
				if h.Get("traceparent") != parent || h.Get(ActiveTraceIDHeader) != "" || h.Get(ActiveSpanIDHeader) != "" || h.Get("tracestate") != "vendor=value" {
					t.Fatalf("leaked, replaced or fabricated carrier: %v", h)
				}
				if parent == "invalid" {
					if got != 403 || len(client.requests) != 0 {
						t.Fatal("malformed original replaced")
					}
					return
				}
				if got != 0 {
					t.Fatalf("unexpected denial %d", got)
				}
			case <-time.After(time.Second):
				t.Fatal("no decision")
			}
			r := <-client.requests
			wantTrace, wantSpan := "0123456789abcdef0123456789abcdef", "2222222222222222"
			if parent != "" {
				wantTrace, wantSpan = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"
			}
			if r.TraceID != wantTrace || r.SpanID != wantSpan {
				t.Fatalf("reference %+v", r)
			}
			if h.Get("traceparent") != parent || h.Get("x-ioc-active-trace-id") != "" || h.Get("x-ioc-active-span-id") != "" {
				t.Fatalf("leaked or fabricated carrier %v", h)
			}
		})
	}
}

func TestActiveSpanBridgeStripsUnmatchedHeaders(t *testing.T) {
	h := headers{":path": "/unmatched", "x-ioc-active-trace-id": "spoof", "x-ioc-active-span-id": "spoof"}
	f := NewHTTPFilter(Config{Routes: routeConfig()}, callbacks{})
	defer f.OnDestroy()
	if f.DecodeHeaders(h, true) != Continue || h.Get("x-ioc-active-trace-id") != "" || h.Get("x-ioc-active-span-id") != "" {
		t.Fatalf("internal header leaked %v", h)
	}
}

func TestActiveSpanBridgeMissingContextCannotFailOpen(t *testing.T) {
	for _, ids := range [][2]string{{"", ""}, {"00000000000000000000000000000000", "2222222222222222"}, {"0123456789abcdef0123456789abcdef", "spoof"}} {
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		f := NewHTTPFilter(Config{ActiveSpanBridge: true, Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}}, cb)
		h := headers{":path": "/v1/chat", ActiveTraceIDHeader: ids[0], ActiveSpanIDHeader: ids[1]}
		f.DecodeHeaders(h, true)
		if got := <-cb.result; got != 403 || len(client.requests) != 0 || h.Get("traceparent") != "" {
			t.Fatalf("missing bridge bypassed or invented context: %d %v", got, h)
		}
		f.OnDestroy()
	}
}

func TestUnconfiguredBridgeHeadersCannotSupplyHTTPActivity(t *testing.T) {
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	routes := routeConfig()
	routes.Routes[0].ActivityContext = "http"
	f := NewHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}}, cb)
	defer f.OnDestroy()
	h := headers{":path": "/v1/chat", ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", ActiveSpanIDHeader: "2222222222222222"}
	f.DecodeHeaders(h, true)
	if got := <-cb.result; got != 403 || len(client.requests) != 0 || h.Get(ActiveTraceIDHeader) != "" || h.Get(ActiveSpanIDHeader) != "" {
		t.Fatalf("spoofed bridge trusted or leaked: %d %v", got, h)
	}
}

type duplicateTraceHeaders struct{ headers }

func (h duplicateTraceHeaders) Values(key string) []string {
	if key == "traceparent" {
		return []string{h.Get(key), h.Get(key)}
	}
	return h.headers.Values(key)
}

func TestActiveSpanBridgeDoesNotRepairEmptyOrDuplicateOriginalCarrier(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		routes := routeConfig()
		routes.Routes[0].ActivityContext = "http"
		f := NewHTTPFilter(Config{ActiveSpanBridge: true, Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}}, cb)
		h := headers{":path": "/v1/chat", "traceparent": "", ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", ActiveSpanIDHeader: "2222222222222222"}
		var request HeaderMap = h
		if duplicate {
			h["traceparent"] = "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01"
			request = duplicateTraceHeaders{h}
		}
		f.DecodeHeaders(request, true)
		if got := <-cb.result; got != 403 || len(client.requests) != 0 {
			t.Fatalf("invalid original replaced by active context: %d", got)
		}
		f.OnDestroy()
	}
}

func TestBoundaryActiveSpanBridgeLinksPublishedChildWithoutCarrier(t *testing.T) {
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
	producer, err := activity.New(activity.Config{Endpoint: server.URL + "/v1/traces", AllowInsecure: true, ServiceName: "boundary", MaxConcurrent: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	f, cb, client := boundaryFilter(t, producer, 100)
	f.cfg.ActiveSpanBridge = true
	h := headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", ActiveTraceIDHeader: "0123456789abcdef0123456789abcdef", ActiveSpanIDHeader: "2222222222222222"}
	f.DecodeHeaders(h, false)
	f.DecodeData([]byte(`{"ask":"hello"}`), true)
	if got := <-cb.result; got != 0 {
		t.Fatalf("boundary denied: %d", got)
	}
	span := (<-received).ResourceSpans[0].ScopeSpans[0].Spans[0]
	r := <-client.requests
	if r.TraceID != "0123456789abcdef0123456789abcdef" || hex.EncodeToString(span.ParentSpanId) != "2222222222222222" || hex.EncodeToString(span.SpanId) != r.SpanID || r.SpanID == "2222222222222222" {
		t.Fatalf("boundary parent/child reference split: %+v %v", r, span)
	}
	if h.Get("traceparent") != "" || h.Get(ActiveTraceIDHeader) != "" || h.Get(ActiveSpanIDHeader) != "" {
		t.Fatalf("boundary fabricated or leaked carrier: %v", h)
	}
	if span.Flags&1 != 1 {
		t.Fatal("required boundary evidence not sampled independently")
	}
	if f.transportParent != "" {
		t.Fatal("invented transport parent carrier")
	}
}
