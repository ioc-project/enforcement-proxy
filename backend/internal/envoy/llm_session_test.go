package envoy

import (
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

const llmTraceparent = "00-0123456789abcdef0123456789abcdef-2222222222222222-01"

func sessionRoutes(protocol string) RouteTable {
	routes := routeConfig()
	routes.Routes[0].Protocol = protocol
	routes.Routes[0].ActivityContext = "http"
	if protocol != "llm" {
		routes.Routes[0].ActivityContext = ""
	}
	return routes
}

// submit runs one request through the filter and returns what reached CF, or nil if it was refused.
func submit(t *testing.T, routes RouteTable, h headers) (*cf.Request, int) {
	t.Helper()
	client := captureCF{requests: make(chan cf.Request, 1)}
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}}, MaxBodyBytes: 100}, cb)
	defer f.OnDestroy()
	f.DecodeHeaders(h, true)
	result := <-cb.result
	select {
	case r := <-client.requests:
		return &r, result
	default:
		return nil, result
	}
}

func TestModelRequestSessionHeaderReachesCFAsRegisteredExtra(t *testing.T) {
	r, result := submit(t, sessionRoutes("llm"), headers{":path": "/v1/chat", "traceparent": llmTraceparent, "x-observe-session-id": "noa-trip-planner-mas_3fa85f64"})
	if r == nil || result != 0 {
		t.Fatalf("the request must be mediated, result=%d", result)
	}
	if r.Extra[cf.KeyObserveSessionID] != "noa-trip-planner-mas_3fa85f64" || r.SpanID != "2222222222222222" {
		t.Fatalf("session or span missing from the submit: %+v", r)
	}
}

func TestModelRequestWithoutSessionHeaderSubmitsNoSessionKey(t *testing.T) {
	r, _ := submit(t, sessionRoutes("llm"), headers{":path": "/v1/chat", "traceparent": llmTraceparent})
	if r == nil {
		t.Fatal("the request must be mediated")
	}
	if _, present := r.Extra[cf.KeyObserveSessionID]; present {
		t.Fatalf("no session was sent, none may be invented: %+v", r.Extra)
	}
}

func TestMalformedModelSessionHeaderIsRefusedBeforeCF(t *testing.T) {
	for _, bad := range []string{"has\ncontrol", string(make([]byte, 257))} {
		r, result := submit(t, sessionRoutes("llm"), headers{":path": "/v1/chat", "traceparent": llmTraceparent, "x-observe-session-id": bad})
		if r != nil || result != 403 {
			t.Fatalf("a malformed session reference must be refused, got result=%d submitted=%v", result, r != nil)
		}
	}
}

func TestSessionHeaderIsIgnoredOutsideModelRoutes(t *testing.T) {
	r, _ := submit(t, sessionRoutes("http"), headers{":path": "/v1/chat", "traceparent": llmTraceparent, "x-observe-session-id": "noa-trip-planner-mas_3fa85f64"})
	if r == nil {
		t.Fatal("the request must be mediated")
	}
	if _, present := r.Extra[cf.KeyObserveSessionID]; present {
		t.Fatalf("only model routes read the header: %+v", r.Extra)
	}
}
