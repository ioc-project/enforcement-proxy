package standalone

import (
	"context"
	"errors"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

type fcf struct{ a req.Action }

func (f fcf) GetDisposition(context.Context, cf.Request) (req.Action, error) { return f.a, nil }
func (f fcf) Close() error                                                   { return nil }

type store struct{ r []req.Record }

func (s *store) Create(_ context.Context, r req.Record) error      { s.r = append(s.r, r); return nil }
func (s *store) Update(context.Context, req.Record) error          { return nil }
func (s *store) Get(context.Context, string) (req.Record, error)   { return req.Record{}, nil }
func (s *store) List(context.Context, req.Query) (req.Page, error) { return req.Page{}, nil }
func (s *store) Filters(context.Context) (req.Filters, error)      { return req.Filters{}, nil }

type completionFailStore struct{ store }

func (s *completionFailStore) Update(context.Context, req.Record) error {
	return errors.New("audit update failed")
}
func TestBlockNeverCallsUpstream(t *testing.T) {
	called := false
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	p, _ := New(Config{Upstream: u, Metadata: StaticRouteMetadata{Routes: map[string]mediation.Metadata{"/": {ItemKind: "http-harness"}}}}, mediation.Service{CF: fcf{req.ActionBlock}, Store: &store{}})
	rr := httptest.NewRecorder()
	p.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/", nil))
	if rr.Code != http.StatusForbidden || called {
		t.Fatalf("code=%d called=%v", rr.Code, called)
	}
}

func TestConfiguredRouteReplacesMalformedTraceparent(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	records := &store{}
	p, err := New(Config{Upstream: u, Metadata: StaticRouteMetadata{Routes: map[string]mediation.Metadata{"/configured": {MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", ItemKind: "http-harness"}}}}, mediation.Service{CF: fcf{req.ActionAllow}, Store: records})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/configured", nil)
	r.Header.Set("traceparent", "not-a-traceparent")
	rr := httptest.NewRecorder()
	p.ServeHTTP(rr, r)
	if rr.Code != http.StatusNoContent || len(records.r) != 1 || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(records.r[0].TraceID) {
		t.Fatalf("code=%d records=%#v", rr.Code, records.r)
	}
}

func TestUpstreamAuditCompletionFailureReturnsBadGateway(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	p, err := New(Config{Upstream: u, Metadata: StaticRouteMetadata{Routes: map[string]mediation.Metadata{"/configured": {MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", ItemKind: "http-harness"}}}}, mediation.Service{CF: fcf{req.ActionAllow}, Store: &completionFailStore{}})
	if err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	p.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/configured", nil))
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("code=%d, want %d", rr.Code, http.StatusBadGateway)
	}
}

func TestConfiguredRouteDowngradesHigherVersionTraceparent(t *testing.T) {
	var upstreamTraceparent string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamTraceparent = r.Header.Get("traceparent")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	records := &store{}
	p, err := New(Config{Upstream: u, Metadata: StaticRouteMetadata{Routes: map[string]mediation.Metadata{"/configured": {MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", ItemKind: "http-harness"}}}}, mediation.Service{CF: fcf{req.ActionAllow}, Store: records})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/configured", nil)
	r.Header.Set("traceparent", "01-0123456789abcdef0123456789abcdef-0123456789abcdef-01-extra")
	p.ServeHTTP(httptest.NewRecorder(), r)
	if len(records.r) != 1 || records.r[0].TraceID != "0123456789abcdef0123456789abcdef" || !strings.HasPrefix(upstreamTraceparent, "00-0123456789abcdef0123456789abcdef-") {
		t.Fatalf("record=%#v upstream traceparent=%q", records.r, upstreamTraceparent)
	}
}

func TestConfiguredRouteDropsTracestateWhenTraceparentIsInvalid(t *testing.T) {
	var upstreamTracestate string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamTracestate = r.Header.Get("tracestate")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	p, err := New(Config{Upstream: u, Metadata: StaticRouteMetadata{Routes: map[string]mediation.Metadata{"/configured": {MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", ItemKind: "http-harness"}}}}, mediation.Service{CF: fcf{req.ActionAllow}, Store: &store{}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/configured", nil)
	r.Header.Set("traceparent", "not-a-traceparent")
	r.Header.Set("tracestate", "vendor=old-parent")
	p.ServeHTTP(httptest.NewRecorder(), r)
	if upstreamTracestate != "" {
		t.Fatalf("tracestate=%q, want discarded", upstreamTracestate)
	}
}
func TestBoundedBodyFailsBeforeCF(t *testing.T) {
	u, _ := url.Parse("http://example.invalid")
	p, _ := New(Config{Upstream: u, MaxBodyBytes: 3, Metadata: StaticRouteMetadata{}}, mediation.Service{})
	rr := httptest.NewRecorder()
	p.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("four")))
	if rr.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code=%d", rr.Code)
	}
}
func TestUnconfiguredRoutePassesThroughWithoutMediation(t *testing.T) {
	called := false
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called = true; w.WriteHeader(http.StatusNoContent) }))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	p, err := New(Config{Upstream: u, Metadata: StaticRouteMetadata{}}, mediation.Service{})
	if err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	p.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/unconfigured", nil))
	if rr.Code != http.StatusNoContent || !called {
		t.Fatalf("code=%d called=%v", rr.Code, called)
	}
}

func TestConfiguredRoutePassesAdapterMetadataAndTraceparent(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	records := &store{}
	p, err := New(Config{Upstream: u, Metadata: StaticRouteMetadata{Routes: map[string]mediation.Metadata{"/configured": {MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", ItemKind: "http-harness", OperatingModel: "black-box"}}}}, mediation.Service{CF: fcf{req.ActionAllow}, Store: records})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/configured", nil)
	r.Header.Set("traceparent", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01")
	rr := httptest.NewRecorder()
	p.ServeHTTP(rr, r)
	if rr.Code != http.StatusNoContent || len(records.r) != 1 || records.r[0].TraceID != "0123456789abcdef0123456789abcdef" || records.r[0].ItemKind != "http-harness" {
		t.Fatalf("code=%d records=%#v", rr.Code, records.r)
	}
}
