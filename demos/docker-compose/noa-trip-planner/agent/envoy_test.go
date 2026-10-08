package main

import (
	"encoding/json"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnvoyPlannerRejectsDifferentActivityWithoutNOACall(t *testing.T) {
	const carrier = "00-11111111111111111111111111111111-2222222222222222-01"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["question"] != "Plan Porto" || body["thread_id"] != "thread" {
			t.Errorf("request=%v", body)
		}
		_, _ = w.Write([]byte(`{"final_answer":"Porto"}`))
	}))
	defer server.Close()
	client := &noaClient{url: server.URL, http: server.Client()}
	handler := adapterHandler(client, "envoy")
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Plan Porto"))
	message.Metadata = map[string]any{"observe": map[string]any{"traceparent": carrier}, "noa_thread_id": "thread"}
	raw, _ := json.Marshal(message)
	for _, test := range []struct {
		parent string
		status int
		calls  uint64
	}{
		{strings.Replace(carrier, "2222222222222222", "3333333333333333", 1), 400, 0}, {carrier, 200, 1},
	} {
		request := httptest.NewRequest("POST", "/", strings.NewReader(string(raw)))
		request.Header.Set("traceparent", test.parent)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.status || client.calls.Load() != test.calls {
			t.Fatalf("status=%d calls=%d body=%s", response.Code, client.calls.Load(), response.Body.String())
		}
	}
}
