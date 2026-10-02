package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReceiverBlockFixture(t *testing.T) {
	registry := newDecisionRegistry()
	handler := newHandlerWithRegistration(nil, registry)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/demo/decisions/block?allow_first=1", nil))
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	trace := strings.Split(body["traceparent"], "-")[1]
	if registry.isBlocked(trace) {
		t.Fatal("sender must be allowed")
	}
	if !registry.isBlocked(trace) || !registry.isBlocked(trace) {
		t.Fatal("receiver and retries must remain denied")
	}
	invalid := httptest.NewRecorder()
	handler.ServeHTTP(invalid, httptest.NewRequest(http.MethodPost, "/demo/decisions/block?allow_first=2", nil))
	if invalid.Code != http.StatusBadRequest {
		t.Fatal(invalid.Code)
	}
}
