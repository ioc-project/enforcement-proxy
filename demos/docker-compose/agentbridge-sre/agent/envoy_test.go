package main

import (
	"encoding/json"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnvoyRemediationRejectsDifferentActivityBeforeExecution(t *testing.T) {
	const carrier = "00-11111111111111111111111111111111-2222222222222222-01"
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("restart staging"))
	message.Metadata = map[string]any{"observe": map[string]any{"traceparent": carrier}}
	raw, _ := json.Marshal(message)
	handler := remediationHandler("envoy")
	for _, test := range []struct {
		parent string
		status int
	}{{carrier, 200}, {strings.Replace(carrier, "2222222222222222", "3333333333333333", 1), 400}} {
		request := httptest.NewRequest("POST", "/", strings.NewReader(string(raw)))
		request.Header.Set("traceparent", test.parent)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.status {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
	}
}
