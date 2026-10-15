package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestBootstrapProcess(t *testing.T) {
	if os.Getenv("TEST_BOOTSTRAP_PROCESS") == "1" {
		main()
		os.Exit(0)
	}
}

func TestBootstrapConfigRejectsIncompleteAndUnknownFields(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"mas_name":"demo","typo":true}`,
		`{"workspace_name":"Default Workspace","mas_name":"demo","mas_description":"fixture","ce_type":"CASA","ce_address":"ce:18001","mas_id_file":"relative"}`,
		`{"workspace_name":"Default Workspace","mas_name":"demo","mas_description":"fixture","ce_type":"CASA","ce_address":"ce:18001","mas_id_file":"/tmp/mas"} {}`,
	} {
		t.Run(body, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bootstrap.json")
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadBootstrapConfig(path); err == nil {
				t.Fatal("invalid bootstrap configuration accepted")
			}
		})
	}
}

func TestEachDemoCreatesItsOwnMASWhenMissing(t *testing.T) {
	for _, tc := range []struct{ demo, name string }{
		{"noa", "ioc-noa-demo"},
	} {
		t.Run(tc.demo, func(t *testing.T) {
			configRoot := filepath.Join("../../../../docker-compose", tc.demo)
			if tc.demo == "noa" {
				configRoot = filepath.Join(configRoot, "config")
			}
			config, err := loadBootstrapConfig(filepath.Join(configRoot, "bootstrap.json"))
			if err != nil {
				t.Fatal(err)
			}
			created := false
			management := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/workspaces":
					_, _ = w.Write([]byte(`{"workspaces":[{"id":"ws","name":"Default Workspace","cfn_id":"cfn"}]}`))
				case "/api/cognition-fabric-nodes":
					_, _ = w.Write([]byte(`{"nodes":[{"id":"cfn","status":"online"}]}`))
				case "/api/workspaces/ws/multi-agentic-systems":
					if r.Method == http.MethodGet {
						_, _ = w.Write([]byte(`{"systems":[{"id":"old","name":"openmic-enforcement-demo"}]}`))
					} else if r.Method == http.MethodPost {
						var body struct {
							Name, Description string
							Agents            []agentConfig
						}
						_ = json.NewDecoder(r.Body).Decode(&body)
						if body.Name != tc.name || body.Description == "" {
							t.Errorf("created wrong MAS: %+v", body)
						}
						if len(body.Agents) != len(config.Agents) || len(body.Agents) == 0 {
							t.Errorf("created MAS with agents %v, want the %d configured", body.Agents, len(config.Agents))
						}
						created = true
						w.WriteHeader(http.StatusCreated)
						_, _ = w.Write([]byte(`{"id":"new-mas"}`))
					} else {
						t.Errorf("unexpected mutation: %s", r.Method)
					}
				default:
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer management.Close()
			t.Setenv("CFN_NAME", "")
			client := managementClient{baseURL: management.URL, client: management.Client(), config: config}
			_, masID, err := client.ensureMAS()
			if err != nil || masID != "new-mas" || !created {
				t.Fatalf("create selected MAS: id=%q error=%v created=%v", masID, err, created)
			}
		})
	}
}

// A bootstrap that ignores its selected demo would reuse mas-other here.
func TestBootstrapUsesSelectedDemoAndPreservesOtherMAS(t *testing.T) {
	directory := t.TempDir()
	configPath, outputPath := filepath.Join(directory, "bootstrap.json"), filepath.Join(directory, "mas-id")
	config, _ := json.Marshal(map[string]string{
		"workspace_name": "Demo Workspace", "mas_name": "selected-demo",
		"mas_description": "Selected local fixture", "ce_type": "CASA",
		"ce_address": "selected-ce:18001", "mas_id_file": outputPath,
	})
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	management := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/workspaces":
			_, _ = w.Write([]byte(`{"workspaces":[{"id":"default","name":"Default Workspace","cfn_id":"node"},{"id":"selected","name":"Demo Workspace","cfn_id":"node"}]}`))
		case "/api/cognition-fabric-nodes":
			_, _ = w.Write([]byte(`{"nodes":[{"id":"node","name":"fixture","status":"online"}]}`))
		case "/api/workspaces/selected/multi-agentic-systems":
			_, _ = w.Write([]byte(`{"systems":[{"id":"mas-other","name":"openmic-enforcement-demo"},{"id":"mas-selected","name":"selected-demo"}]}`))
		case "/api/cognition-engines":
			_, _ = w.Write([]byte(`{"cognition_engines":[{"id":"ce-other","ce_type":"CASA","base_url":"demo-fake-ce:18001"},{"id":"ce-selected","ce_type":"CASA","base_url":"selected-ce:18001"}]}`))
		case "/api/workspaces/selected/multi-agentic-systems/mas-selected/cognition-engines":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["ce_id"] != "ce-selected" {
				t.Errorf("associated CE = %q", body["ce_id"])
			}
			w.WriteHeader(http.StatusConflict) // Already associated is idempotent.
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer management.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBootstrapProcess$")
	command.Env = append(os.Environ(), "TEST_BOOTSTRAP_PROCESS=1", "DEMO_BOOTSTRAP_CONFIG="+configPath, "MGMT_URL="+management.URL, "CFN_NAME=fixture")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("selected bootstrap failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(outputPath)
	if err != nil || string(data) != "mas-selected\n" {
		t.Fatalf("selected MAS = %q, error=%v", data, err)
	}
}

func TestEnsureMASAddsMissingAgentsToAnExistingMASAndKeepsTheOthers(t *testing.T) {
	var updated map[string][]map[string]any
	management := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/workspaces":
			_, _ = w.Write([]byte(`{"workspaces":[{"id":"ws","name":"Default Workspace","cfn_id":"cfn"}]}`))
		case r.URL.Path == "/api/cognition-fabric-nodes":
			_, _ = w.Write([]byte(`{"nodes":[{"id":"cfn","status":"online"}]}`))
		case r.URL.Path == "/api/workspaces/ws/multi-agentic-systems":
			_, _ = w.Write([]byte(`{"systems":[{"id":"mas","name":"demo","agents":[{"agent_id":"a1","name":"by hand","config":{"k":"v"}}]}]}`))
		case r.URL.Path == "/api/workspaces/ws/multi-agentic-systems/mas" && r.Method == http.MethodPut:
			_ = json.NewDecoder(r.Body).Decode(&updated)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer management.Close()
	t.Setenv("CFN_NAME", "")
	config := bootstrapConfig{WorkspaceName: "Default Workspace", MASName: "demo",
		Agents: []agentConfig{{AgentID: "a1", Name: "one"}, {AgentID: "a2", Name: "two", URL: "http://a2"}}}
	client := managementClient{baseURL: management.URL, client: management.Client(), config: config}
	if _, masID, err := client.ensureMAS(); err != nil || masID != "mas" {
		t.Fatalf("ensure MAS: id=%q error=%v", masID, err)
	}
	agents := updated["agents"]
	if len(agents) != 2 || agents[0]["name"] != "by hand" || agents[1]["agent_id"] != "a2" || agents[1]["url"] != "http://a2" {
		t.Fatalf("updated agents = %v", agents)
	}
}

func TestEnsureMASDoesNotUpdateWhenEveryAgentIsListed(t *testing.T) {
	management := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/workspaces":
			_, _ = w.Write([]byte(`{"workspaces":[{"id":"ws","name":"Default Workspace","cfn_id":"cfn"}]}`))
		case "/api/cognition-fabric-nodes":
			_, _ = w.Write([]byte(`{"nodes":[{"id":"cfn","status":"online"}]}`))
		case "/api/workspaces/ws/multi-agentic-systems":
			_, _ = w.Write([]byte(`{"systems":[{"id":"mas","name":"demo","agents":[{"agent_id":"a1"}]}]}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer management.Close()
	t.Setenv("CFN_NAME", "")
	config := bootstrapConfig{WorkspaceName: "Default Workspace", MASName: "demo", Agents: []agentConfig{{AgentID: "a1", Name: "one"}}}
	client := managementClient{baseURL: management.URL, client: management.Client(), config: config}
	if _, _, err := client.ensureMAS(); err != nil {
		t.Fatal(err)
	}
}

func TestBootstrapConfigRejectsInvalidAgents(t *testing.T) {
	base := `{"workspace_name":"w","mas_name":"m","mas_description":"d","ce_type":"CASA","ce_address":"ce:1","mas_id_file":"/tmp/mas","agents":%s}`
	for _, agents := range []string{`[{"agent_id":"","name":"x"}]`, `[{"agent_id":"a"}]`, `[{"agent_id":"a","name":"x"},{"agent_id":"a","name":"y"}]`} {
		path := filepath.Join(t.TempDir(), "bootstrap.json")
		if err := os.WriteFile(path, []byte(fmt.Sprintf(base, agents)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadBootstrapConfig(path); err == nil {
			t.Errorf("agents %s accepted", agents)
		}
	}
}

// bootstrap=no runs this one-shot only to satisfy the Compose dependency graph: it must neither need a
// configuration nor reach the management plane, and it must leave the MAS ID file alone.
func TestBootstrapSkipModeTouchesNothing(t *testing.T) {
	directory := t.TempDir()
	idFile := filepath.Join(directory, "mas-id")
	if err := os.WriteFile(idFile, []byte("from-the-cfn-ui\n"), 0600); err != nil {
		t.Fatal(err)
	}
	requested := false
	management := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer management.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBootstrapProcess$")
	command.Env = append(os.Environ(), "TEST_BOOTSTRAP_PROCESS=1", "DEMO_BOOTSTRAP_SKIP=1",
		"DEMO_BOOTSTRAP_CONFIG="+filepath.Join(directory, "missing.json"), "MGMT_URL="+management.URL)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("skipped bootstrap failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(idFile)
	if err != nil || string(data) != "from-the-cfn-ui\n" || requested {
		t.Fatalf("skip mode changed state: id=%q error=%v requested=%v", data, err, requested)
	}
}
