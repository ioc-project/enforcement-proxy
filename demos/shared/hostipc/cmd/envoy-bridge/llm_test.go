package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLLMGatewayFixedDestinationAndCredentials(t *testing.T) {
	calls := 0
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/chat/completions" || string(body) != `{"messages":[]}` || r.Header.Get("Authorization") != "Bearer provider-secret" {
			t.Errorf("incorrect upstream request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: accepted\n\n")
	}))
	defer provider.Close()
	handler, err := llmHandler(provider.URL+"/v1", "provider-secret", provider.Client())
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"messages":[]}`))
	request.Header.Set("Authorization", "Bearer attacker")
	handler.ServeHTTP(response, request)
	if calls != 1 || response.Code != 200 || response.Body.String() != "data: accepted\n\n" {
		t.Fatalf("calls=%d response=%v", calls, response)
	}
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/arbitrary", strings.NewReader(`{}`)))
	if calls != 1 {
		t.Fatal("unsupported operation reached provider")
	}
}

func TestLLMGatewayRejectsPlaintextProvider(t *testing.T) {
	if _, err := llmHandler("http://provider.example/v1", "key", http.DefaultClient); err == nil {
		t.Fatal("plaintext provider accepted")
	}
}
