package filter

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/sidecar"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type cfClient struct {
	action req.Action
	err    error
}

func (c cfClient) GetDisposition(context.Context, cf.Request) (req.Action, error) {
	return c.action, c.err
}
func (cfClient) Close() error { return nil }

type store struct {
	mu      sync.Mutex
	records []req.Record
}

func (s *store) Create(_ context.Context, r req.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, r)
	return nil
}

type headers map[string]string

func (h headers) Get(key string) string { return h[key] }
func (h headers) Set(key, value string) { h[key] = value }

type callbacks struct{ result chan int }

func (c callbacks) Continue()                           { c.result <- 0 }
func (c callbacks) SendLocalReply(status int, _ string) { c.result <- status }

func routeConfig() sidecar.RouteTable {
	return sidecar.RouteTable{Direction: "outbound", Routes: []sidecar.Route{{Path: "/v1/chat", MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", Protocol: "http", ItemKind: "http", OperatingModel: "black-box"}}}
}

func TestUnconfiguredRouteBypassesMediation(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/health"}, true); got != Continue {
		t.Fatalf("status=%v", got)
	}
	select {
	case value := <-cb.result:
		t.Fatalf("callback=%d", value)
	default:
	}
}

func TestConfiguredAllowContinuesAndPreservesTraceparent(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	h := headers{":path": "/v1/chat", "content-type": "application/json", "traceparent": "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"}
	if got := f.DecodeHeaders(h, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
	if h.Get("traceparent") != "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01" {
		t.Fatalf("traceparent=%q", h.Get("traceparent"))
	}
}

func TestConfiguredAllowPreservesValidFutureTraceparentVersion(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	h := headers{":path": "/v1/chat", "traceparent": "01-0123456789abcdef0123456789abcdef-0123456789abcdef-01"}
	if got := f.DecodeHeaders(h, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
	if h.Get("traceparent") != "01-0123456789abcdef0123456789abcdef-0123456789abcdef-01" {
		t.Fatalf("traceparent=%q", h.Get("traceparent"))
	}
}

func TestConfiguredBlockReplies403(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionBlock}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 403 {
		t.Fatalf("reply=%d", got)
	}
}

func TestConfiguredCFErrorReplies503(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{err: errors.New("unavailable")}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 503 {
		t.Fatalf("reply=%d", got)
	}
}

func TestConfiguredDeferredActionReplies502(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionInject}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 502 {
		t.Fatalf("reply=%d", got)
	}
}

func TestConfiguredBodyAboveLimitReplies413BeforeCF(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 3}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, false); got != StopAndBuffer {
		t.Fatalf("status=%v", got)
	}
	if got := f.DecodeData([]byte("four"), true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 413 {
		t.Fatalf("reply=%d", got)
	}
}

func TestConfiguredRequestWithTrailersIsMediated(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: &store{}, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, false); got != StopAndBuffer {
		t.Fatalf("headers status=%v", got)
	}
	if got := f.DecodeData([]byte("chunk"), false); got != StopAndBuffer {
		t.Fatalf("data status=%v", got)
	}
	if got := f.DecodeTrailers(); got != Running {
		t.Fatalf("trailers status=%v", got)
	}
	if got := <-cb.result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
}

func TestResponseBodyMarksAllowedAuditCompleted(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if got := f.DecodeHeaders(headers{":path": "/v1/chat"}, true); got != Running {
		t.Fatalf("status=%v", got)
	}
	if got := <-cb.result; got != 0 {
		t.Fatalf("reply=%d", got)
	}
	if got := f.EncodeHeaders(false); got != Continue {
		t.Fatalf("status=%v", got)
	}
	if got := f.EncodeData(true); got != Continue {
		t.Fatalf("status=%v", got)
	}
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if audit.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("record=%#v", audit.records[0])
	}
}

func TestResponseTrailersMarkAllowedAuditCompleted(t *testing.T) {
	cb := callbacks{result: make(chan int, 1)}
	audit := &store{}
	f := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: cfClient{action: req.ActionAllow}, Store: audit, Capture: mediation.CapturePolicy{MaxBytes: 100}}, MaxBodyBytes: 100}, cb)
	if f.DecodeHeaders(headers{":path": "/v1/chat"}, true) != Running || <-cb.result != 0 {
		t.Fatal("allow mediation did not continue")
	}
	f.EncodeHeaders(false)
	f.EncodeTrailers()
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.records) != 1 || audit.records[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%#v", audit.records)
	}
}
