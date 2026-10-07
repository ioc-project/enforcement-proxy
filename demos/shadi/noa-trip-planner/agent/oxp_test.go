package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
)

func TestCallerPublishesExactMessageBeforeSending(t *testing.T) {
	exported := make(chan []byte, 1)
	var visible atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/traces" {
			body, _ := io.ReadAll(r.Body)
			exported <- body
			w.Header().Set("Content-Type", "application/x-protobuf")
			return
		}
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/spans/") {
			if visible.Add(1) == 1 {
				w.WriteHeader(404)
			}
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(500)
	}))
	defer server.Close()
	masFile := filepath.Join(t.TempDir(), "mas-id")
	if err := os.WriteFile(masFile, []byte("mas\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAS_ID_FILE", masFile)
	t.Setenv("OXP_API_URL", server.URL)
	t.Setenv("OXP_OTLP_URL", server.URL)
	called := false
	handler := callerHandler(func(ctx context.Context, request *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		called = true
		var payload []byte
		select {
		case payload = <-exported:
		default:
			t.Error("send occurred before OTLP publication")
		}
		if visible.Load() < 2 {
			t.Error("send occurred before OXP read visibility")
		}
		message, _ := json.Marshal(request.Message)
		hash := sha256.Sum256(message)
		if !bytes.Contains(payload, message) || !bytes.Contains(payload, []byte(hex.EncodeToString(hash[:]))) {
			t.Error("published message/hash differs from outgoing message")
		}
		carrier, _ := request.Message.Metadata["observe"].(map[string]any)
		tp, _ := carrier["traceparent"].(string)
		parts := strings.Split(tp, "-")
		if len(parts) != 4 || parts[1] != "0123456789abcdef0123456789abcdef" || parts[2] == "1111111111111111" {
			t.Errorf("child traceparent = %q", tp)
		}
		metadata, _ := hostipc.MetadataFromContext(ctx)
		if metadata["traceparent"] != tp || request.Message.Metadata["noa_thread_id"] != "thread-7" {
			t.Error("activity/context metadata was not preserved")
		}
		return &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}}, nil
	})
	r := httptest.NewRequest("POST", "/api/ask", strings.NewReader(`{"question":"Plan Porto","thread_id":"thread-7"}`))
	r.Header.Set("traceparent", "00-0123456789abcdef0123456789abcdef-1111111111111111-01")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 200 || !called {
		t.Fatalf("status=%d called=%v body=%s", w.Code, called, w.Body.String())
	}
}

func TestCallerDoesNotSendIfPublicationFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer server.Close()
	masFile := filepath.Join(t.TempDir(), "mas-id")
	if err := os.WriteFile(masFile, []byte("mas\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAS_ID_FILE", masFile)
	t.Setenv("OXP_API_URL", server.URL)
	t.Setenv("OXP_OTLP_URL", server.URL)
	called := false
	handler := callerHandler(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		called = true
		return &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}}, nil
	})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/api/ask", strings.NewReader(`{"question":"Plan Porto"}`)))
	if called || w.Code != 503 {
		t.Fatalf("called=%v status=%d", called, w.Code)
	}
}
