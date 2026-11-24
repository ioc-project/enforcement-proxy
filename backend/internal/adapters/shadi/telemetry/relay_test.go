// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestRelayAcceptsOnlyOTLPOnFixedCollector(t *testing.T) {
	calls := 0
	handler := relay(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != Collector+"/v1/logs" || r.Method != "POST" ||
			r.Header.Get("Content-Type") != "application/x-protobuf" ||
			r.Header.Get("Content-Encoding") != "gzip" || r.Header.Get("Authorization") != "" {
			t.Fatalf("unexpected collector request: %s %v", r.URL, r.Header)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "telemetry" {
			t.Fatalf("collector body = %q, %v", body, err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("accepted"))}, nil
	})})
	valid := httptest.NewRequest(http.MethodPost, "/v1/logs", strings.NewReader("telemetry"))
	valid.Header.Set("Content-Type", "application/x-protobuf")
	valid.Header.Set("Content-Encoding", "gzip")
	valid.Header.Set("Authorization", "test-only")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, valid)
	if recorder.Code != 200 || recorder.Body.String() != "accepted" || calls != 1 {
		t.Fatalf("valid relay request: %d %q, outbound calls %d", recorder.Code, recorder.Body.String(), calls)
	}
	for _, test := range []struct {
		method, path, mime, body string
		status                   int
	}{
		{"GET", "/v1/logs", "application/x-protobuf", "", 405},
		{"POST", "/v1/logs?tenant=x", "application/x-protobuf", "", 404},
		{"POST", "/health", "application/x-protobuf", "", 404},
		{"POST", "/v1/traces", "application/json", "{}", 415},
		{"POST", "/v1/metrics", "application/x-protobuf", strings.Repeat("a", maxPayload+1), 413},
	} {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("Content-Type", test.mime)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.status || calls != 1 {
			t.Fatalf("%s %s: %d, outbound calls %d", test.method, test.path, response.Code, calls)
		}
	}
}
