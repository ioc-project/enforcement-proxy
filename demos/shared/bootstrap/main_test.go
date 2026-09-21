package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEnsureDemoCASAAssociatesTheGRPCFixture(t *testing.T) {
	management := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/cognition-engines":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"cognition_engines":[{"id":"ce-demo","ce_type":"CASA","base_url":"demo-fake-ce:18001"}]}`))
		case "/api/workspaces/workspace-demo/multi-agentic-systems/mas-demo/cognition-engines":
			w.WriteHeader(http.StatusCreated)
		default:
			t.Fatalf("unexpected request path: %s", r.URL.Path)
		}
	}))
	defer management.Close()

	client := managementClient{baseURL: management.URL, client: management.Client()}
	if err := client.ensureDemoCASA("workspace-demo", "mas-demo"); err != nil {
		t.Fatalf("associate gRPC Fake CE: %v", err)
	}
}
