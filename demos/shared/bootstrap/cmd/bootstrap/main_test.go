package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEnsureMASAssociatesDefaultWorkspaceWithTheRegisteredCFN(t *testing.T) {
	workspaceAssociated := false
	management := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/workspaces":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"workspaces":[{"id":"workspace-demo","name":"Default Workspace","cfn_id":null}]}`))
		case "/api/cognition-fabric-nodes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"nodes":[{"id":"cfn-demo","status":"online"}]}`))
		case "/api/workspaces/workspace-demo":
			if r.Method != http.MethodPut {
				t.Fatalf("workspace method = %s, want PUT", r.Method)
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if string(body) != `{"cfn_id":"cfn-demo"}` {
				t.Fatalf("workspace update = %s", body)
			}
			workspaceAssociated = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"workspace-demo","name":"Default Workspace","cfn_id":"cfn-demo"}`))
		case "/api/workspaces/workspace-demo/multi-agentic-systems":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"systems":[{"id":"mas-demo","name":"openmic-enforcement-demo"}]}`))
		default:
			t.Fatalf("unexpected request path: %s", r.URL.Path)
		}
	}))
	defer management.Close()

	client := managementClient{baseURL: management.URL, client: management.Client(), config: bootstrapConfig{WorkspaceName: "Default Workspace", MASName: "openmic-enforcement-demo"}}
	workspaceID, masID, err := client.ensureMAS()
	if err != nil {
		t.Fatalf("ensure MAS: %v", err)
	}
	if workspaceID != "workspace-demo" || masID != "mas-demo" {
		t.Fatalf("ensure MAS = (%q, %q), want workspace-demo, mas-demo", workspaceID, masID)
	}
	if !workspaceAssociated {
		t.Fatal("Default Workspace was not associated with the registered CFN")
	}
}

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

	client := managementClient{baseURL: management.URL, client: management.Client(), config: bootstrapConfig{CEType: "CASA", CEAddress: "demo-fake-ce:18001"}}
	if err := client.ensureDemoCASA("workspace-demo", "mas-demo"); err != nil {
		t.Fatalf("associate gRPC Fake CE: %v", err)
	}
}
