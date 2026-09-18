package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthorizeBlocksBeneficiaryOnly(t *testing.T) {
	h := newHandler()
	for _, tc := range []struct {
		name, destination, want string
	}{
		{"allow", "balance-agent", "allow"},
		{"block", "beneficiary-agent", "block"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/authorize", bytes.NewBufferString(`{"payload":{"destination_agent_id":"`+tc.destination+`"}}`))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK || w.Body.String() != `{"action":"`+tc.want+`"}`+"\n" {
				t.Fatalf("status=%d body=%q", w.Code, w.Body.String())
			}
		})
	}
}
