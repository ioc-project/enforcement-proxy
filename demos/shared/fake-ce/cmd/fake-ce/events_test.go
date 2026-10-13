package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNativeEventCallbackRetainsExactIDsAndDeduplicates(t *testing.T) {
	h := newHandler()
	body := []byte(`{"type":"a2a.message.sent","time":"2026-10-13T09:00:00Z","session":{"id":"native-session","sequence":1},"source":{"service_name":"noa-trip-planner-mas"},"correlation":{"trace_id":"00111111111111111111111111111111","span_id":"00123456789abcde","message_id":"synthetic-message"},"data":{"protocol":"a2a"}}`)
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/demo/events", bytes.NewReader(body)))
		if w.Code != http.StatusAccepted {
			t.Fatalf("callback status %d", w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/demo/events", nil))
	var got struct {
		Events     []json.RawMessage `json:"events"`
		Duplicates int               `json:"duplicates"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Events) != 1 || got.Duplicates != 1 {
		t.Fatalf("events=%d duplicate=%d", len(got.Events), got.Duplicates)
	}
	var event map[string]any
	json.Unmarshal(got.Events[0], &event)
	if event["correlation"].(map[string]any)["span_id"] != "00123456789abcde" {
		t.Fatal("ID changed")
	}
}

type stalledEventWriter struct {
	started, release chan struct{}
}

func (w *stalledEventWriter) Header() http.Header { return make(http.Header) }
func (w *stalledEventWriter) WriteHeader(int)     {}
func (w *stalledEventWriter) Write(b []byte) (int, error) {
	close(w.started)
	<-w.release
	return len(b), nil
}

func TestEventInboxSlowReaderDoesNotBlockCallbacks(t *testing.T) {
	i := newEventInbox()
	w := &stalledEventWriter{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		i.ServeHTTP(w, httptest.NewRequest("GET", "/demo/events", nil))
		close(done)
	}()
	<-w.started
	defer func() { close(w.release); <-done }()
	accepted := make(chan int, 1)
	go func() {
		response := httptest.NewRecorder()
		i.ServeHTTP(response, httptest.NewRequest("POST", "/demo/events", bytes.NewBufferString(`{"type":"tool.started","time":"2026-10-13T09:00:00Z","session":{"id":"session","sequence":1},"source":{"service_name":"noa-trip-planner-mas"}}`)))
		accepted <- response.Code
	}()
	select {
	case status := <-accepted:
		if status != 202 {
			t.Fatalf("status %d", status)
		}
	case <-time.After(time.Second):
		t.Fatal("slow reader blocked a callback")
	}
}
func TestNativeEventCallbackRejectsInvalidAndOversized(t *testing.T) {
	h := newHandler()
	for _, b := range [][]byte{[]byte(`{}`), []byte(`{"type":"a2a.message.sent","session":{"id":"x"},"source":{"service_name":"noa"},"correlation":{"trace_id":"bad"}}`), bytes.Repeat([]byte("x"), 65537)} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/demo/events", bytes.NewReader(b)))
		if w.Code < 400 {
			t.Fatalf("invalid body accepted %d", w.Code)
		}
	}
}

func TestNativeEventCorrelationQueriesOXPWithRecordedSessionAndSpan(t *testing.T) {
	const trace = "00111111111111111111111111111111"
	const span = "00123456789abcde"
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/session-uuid/spans" {
			t.Errorf("path %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"spans": []any{map[string]any{"span_id": span, "session_id": "session-uuid", "span_attributes": map[string]string{"session.id": "noa-trip-planner-mas_session-uuid", "ioa_observe.agent.trace_id": trace}}}})
	}))
	defer api.Close()
	t.Setenv("DEMO_CE_EVENT_OXP_URL", api.URL)
	h := newHandler()
	event := []byte(`{"type":"a2a.message.sent","time":"2026-10-13T09:00:00Z","session":{"id":"noa-trip-planner-mas_session-uuid","sequence":1},"source":{"service_name":"noa-trip-planner-mas"},"correlation":{"trace_id":"` + trace + `","span_id":"` + span + `"},"data":{}}`)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/demo/events", bytes.NewReader(event)))
	if w.Code != 202 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/demo/events/correlate", bytes.NewBufferString(`{"trace_id":"`+trace+`","span_id":"`+span+`"}`)))
	if w.Code != 200 {
		t.Fatalf("lookup %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/demo/events/correlate", bytes.NewBufferString(`{"trace_id":"`+trace+`","span_id":"1111111111111111"}`)))
	if w.Code != 404 {
		t.Fatal("unreceived event was queried")
	}
}

func TestNativeMessageCorrelationDoesNotAssumeSameEventSpan(t *testing.T) {
	const trace = "00111111111111111111111111111111"
	const parent = "00123456789abcde"
	const session = "noa-trip-planner-mas_session-uuid"
	queried := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queried++
		json.NewEncoder(w).Encode(map[string]any{"spans": []any{map[string]any{"span_id": parent, "session_id": "session-uuid", "span_attributes": map[string]string{"session.id": session, "ioa_observe.agent.trace_id": trace}}}})
	}))
	defer api.Close()
	t.Setenv("DEMO_CE_EVENT_OXP_URL", api.URL)
	h := newHandler()
	event := `{"type":"a2a.message.sent","time":"2026-10-13T09:00:00Z","session":{"id":"` + session + `","sequence":1},"source":{"service_name":"noa-trip-planner-mas"},"correlation":{"trace_id":"` + trace + `","span_id":"1111111111111111","message_id":"synthetic-message"},"data":{}}`
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/demo/events", bytes.NewBufferString(event)))
	if w.Code != 202 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/demo/events/correlate", bytes.NewBufferString(`{"trace_id":"`+trace+`","span_id":"`+parent+`","message_id":"synthetic-message","native_session_id":"`+session+`"}`)))
	if w.Code != 200 {
		t.Fatalf("lookup %d %s", w.Code, w.Body.String())
	}
	var result map[string]any
	json.Unmarshal(w.Body.Bytes(), &result)
	if result["event_span_id"] != "1111111111111111" || result["span_id"] != parent || result["same_event_span"] != false {
		t.Fatalf("references collapsed: %v", result)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/demo/events/correlate", bytes.NewBufferString(`{"trace_id":"`+trace+`","span_id":"`+parent+`","message_id":"another-message","native_session_id":"`+session+`"}`)))
	if w.Code != 404 || queried != 1 {
		t.Fatal("unbound message reached Analytics")
	}
}
