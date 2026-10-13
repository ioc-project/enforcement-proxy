package envoy

import (
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"testing"
	"time"
)

func TestMCPObservePayloadReferenceAndNoHeaderGeneration(t *testing.T) {
	for _, transport := range []string{"", "00-0123456789abcdef0123456789abcdef-2222222222222222-01"} {
		routes := routeConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		f := NewHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
		h := headers{":path": "/v1/chat"}
		if transport != "" {
			h["traceparent"] = transport
		}
		f.DecodeHeaders(h, false)
		f.DecodeData([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"synthetic","_meta":{"traceparent":"00-00111111111111111111111111111111-00123456789abcde-03"}}}`), true)
		select {
		case status := <-cb.result:
			if status != 0 {
				t.Fatalf("status %d", status)
			}
		case <-time.After(time.Second):
			t.Fatal("no decision")
		}
		request := <-client.requests
		if request.TraceID != "00111111111111111111111111111111" || request.SpanID != "00123456789abcde" {
			t.Fatalf("wrong reference: %+v", request)
		}
		if h["traceparent"] != transport {
			t.Fatal("HTTP carrier manufactured or changed")
		}
		f.OnDestroy()
	}
}
func TestMCPObserveInvalidContextCannotFallbackOrFailOpen(t *testing.T) {
	for _, body := range []string{`{"method":"tools/call","params":{"name":"x"}}`, `{"method":"tools/list","params":{"_meta":{"traceparent":"bad"}}}`, `{"method":"tools/call","params":{"_meta":{"traceparent":7}}}`, `{"method":"tools/list","params":{"_meta":[]}}`, `{"method":"tools/call","params":{"_meta":{"traceparent":"bad","traceparent":"00-00111111111111111111111111111111-00123456789abcde-01"}}}`} {
		routes := routeConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		saved := &store{}
		f := NewHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: saved, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
		f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
		f.DecodeData([]byte(body), true)
		if <-cb.result != 403 || len(client.requests) != 0 {
			t.Fatalf("invalid MCP context admitted: %s", body)
		}
		f.OnDestroy()
		if len(saved.records) != 1 || saved.records[0].TraceID != "0123456789abcdef0123456789abcdef" || saved.records[0].SpanID != "2222222222222222" {
			t.Fatal("rejection lost diagnostic HTTP reference")
		}
	}
}
func TestMCPControlUsesOnlyExistingHeaderWithoutMetadata(t *testing.T) {
	for _, body := range []string{"", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`} {
		routes := routeConfig()
		routes.Routes[0].Protocol = "mcp"
		routes.Routes[0].ActivityContext = "mcp_observe"
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		f := NewHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 65536}, cb)
		f.DecodeHeaders(headers{":path": "/v1/chat", "traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, false)
		f.DecodeData([]byte(body), true)
		if <-cb.result != 0 {
			t.Fatal("control with valid existing header rejected")
		}
		request := <-client.requests
		if request.SpanID != "2222222222222222" {
			t.Fatal("control header not selected")
		}
		f.OnDestroy()
	}
}
func TestObserveModesNeverGenerateMissingHTTPContext(t *testing.T) {
	for _, mode := range []string{"a2a_observe", "mcp_observe", "http"} {
		routes := routeConfig()
		routes.Routes[0].ActivityContext = mode
		if mode == "a2a_observe" {
			routes = a2aContextRoutes(t)
		}
		if mode == "mcp_observe" {
			routes.Routes[0].Protocol = "mcp"
		}
		client := captureCF{requests: make(chan cf.Request, 1)}
		cb := callbacks{result: make(chan int, 1)}
		f := NewHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: 65536}, cb)
		h := headers{":path": "/v1/chat"}
		f.DecodeHeaders(h, true)
		if <-cb.result != 403 || len(client.requests) != 0 || h["traceparent"] != "" {
			t.Fatalf("mode %s manufactured context or admitted missing reference", mode)
		}
		f.OnDestroy()
	}
}
