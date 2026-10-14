package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

const fixtureEvent = `{"type":"a2a.message.sent","time":"2026-10-14T09:00:00Z","session":{"id":"s","sequence":1},"source":{"service_name":"noa-trip-planner-mas"},"correlation":{"trace_id":"00111111111111111111111111111111","span_id":"00123456789abcde"}}`

func TestFixtureProfileAcceptsExporterCallbacks(t *testing.T) {
	h := newHandler()
	post := func(body string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/events", bytes.NewBufferString(body)))
		return w.Code
	}
	if code := post(fixtureEvent); code != http.StatusAccepted {
		t.Fatalf("valid event: status %d", code)
	}
	if code := post(`{"type":"a2a.message.sent"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid event: status %d", code)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/events?trace_id=00111111111111111111111111111111&span_id=00123456789abcde", nil))
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("a2a.message.sent")) {
		t.Fatalf("lookup: %d %s", w.Code, w.Body.String())
	}
}
