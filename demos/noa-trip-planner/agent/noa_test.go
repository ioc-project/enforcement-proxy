package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Catches loss of session identity, duplicate calls and false success on HTTP errors.
func TestNOARequestAndCounter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method != "POST" || r.URL.Path != "/ask" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["question"] != "Plan a day in Porto" || body["thread_id"] != "thread-7" || body["debugging"] != false {
			t.Errorf("unexpected payload: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answer":"Visit the river"}`))
	}))
	defer server.Close()
	client := &noaClient{url: server.URL, http: server.Client()}
	answer, err := client.ask(context.Background(), "Plan a day in Porto", "thread-7")
	if err != nil || !strings.Contains(answer, "Visit the river") || client.calls.Load() != 1 {
		t.Fatalf("answer=%s err=%v calls=%d", answer, err, client.calls.Load())
	}
}

func TestNOAFailuresDoNotBecomeSuccessfulArtifacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"upstream error", 503, "private upstream error"},
		{"malformed JSON", 200, "not-json"},
		{"oversize", 200, strings.Repeat("x", 1024*1024+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client := &noaClient{url: server.URL, http: server.Client()}
			if answer, err := client.ask(context.Background(), "question", "thread"); err == nil || answer != "" {
				t.Fatalf("false success: %q %v", answer, err)
			}
		})
	}
}

func TestNOACancelAndRedirect(t *testing.T) {
	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer server.Close()
	client := &noaClient{url: server.URL, http: boundedHTTPClient(time.Second)}
	if _, err := client.ask(context.Background(), "question", "thread"); err == nil || hits != 0 {
		t.Fatalf("redirect followed: hits=%d err=%v", hits, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.ask(ctx, "question", "thread"); err == nil {
		t.Fatal("cancel ignored")
	}
}
