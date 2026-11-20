// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/ingress"
)

func TestPublicSHADiIngressForwardsOnlyTheCallerContract(t *testing.T) {
	type request struct{ method, path, body, trace, spoofed string }
	seen := make(chan request, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen <- request{r.Method, r.URL.Path, string(body), r.Header.Get("Traceparent"), r.Header.Get("X-Forwarded-For")}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	handler := ingress.Handler(target, upstream.Client().Transport)

	for _, rejected := range []struct{ method, path string }{
		{"POST", "/shadi/execute"}, {"GET", "/execution-count"}, {"GET", "/ask"},
		{"POST", "/ask?target=elsewhere"}, {"POST", "/%61sk"},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(rejected.method, rejected.path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d", rejected.method, rejected.path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/ask", strings.NewReader(strings.Repeat("x", (64<<10)+1))))
	if w.Code != http.StatusRequestEntityTooLarge || len(seen) != 0 {
		t.Fatalf("oversized body reached caller: %d, %d upstream calls", w.Code, len(seen))
	}

	const trace = "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"
	ask := httptest.NewRequest("POST", "/ask", strings.NewReader(`{"question":"test"}`))
	ask.Header.Set("Content-Type", "application/json")
	ask.Header.Set("Traceparent", trace)
	ask.Header.Set("X-Forwarded-For", "203.0.113.1")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, ask)
	if w.Code != http.StatusForbidden || len(seen) != 1 {
		t.Fatalf("caller decision was not returned: status=%d calls=%d", w.Code, len(seen))
	}
	if got := <-seen; got != (request{"POST", "/ask", `{"question":"test"}`, trace, ""}) {
		t.Fatalf("unexpected caller request: %+v", got)
	}
}
