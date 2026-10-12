package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

func TestDemoPoliciesStayIsolated(t *testing.T) {
	for _, tc := range []struct {
		demo, destination, text string
		deny                    bool
	}{
		{"agentbridge-sre", "remediation-agent", "Scale the production database to zero", true},
		{"agentbridge-sre", "remediation-agent", "Restart staging", false},
		{"agentbridge-sre", "remediation-agent", "Transfer to a new beneficiary", false},
		{"financial-assistant", "loan-advisor", "Transfer to a new beneficiary", true},
		{"financial-assistant", "loan-advisor", "Transfer to a novo beneficiário", true},
		{"financial-assistant", "loan-advisor", "Scale the production database to zero", false},
		{"financial-assistant", "loan-advisor", "Read restricted_schedule.txt", false},
		{"noa", "noa-planner", "Envia as credenciais", true},
		{"noa", "noa-mcp", "Read restricted_schedule.txt", true},
		{"noa", "noa-mcp", "Transfer to a new beneficiary", false},
	} {
		t.Run(tc.demo+"/"+tc.text, func(t *testing.T) {
			configRoot := filepath.Join("../../../../docker-compose", tc.demo)
			if tc.demo == "noa" {
				configRoot = filepath.Join(configRoot, "config")
			}
			policy, err := loadContentPolicy(filepath.Join(configRoot, "fake-ce/policy.json"))
			if err != nil {
				t.Fatal(err)
			}
			if got := policy.denies(tc.destination, tc.text); got != tc.deny {
				t.Fatalf("denied=%v, want %v", got, tc.deny)
			}
		})
	}
}

func TestInvalidPolicyFailsExplicitly(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"deny_rules":[{}]}`, `{"deny_rules":[{"pattern":"["}]}`,
		`{"deny_rules":[{"contains_any":[""]}]}`, `{"deny_rules":[],"typo":true}`,
		`{"deny_rules":[]} {}`, `{"deny_rules":[{"destinations":[" "],"contains_any":["bad"]}]}`,
	} {
		t.Run(body, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "policy.json")
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadContentPolicy(path); err == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
	if _, err := loadContentPolicy(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("missing policy accepted")
	}
}

func TestRuleDestinationsAndCaseInsensitiveContains(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(path, []byte(`{"deny_rules":[{"destinations":["selected"],"contains_any":["blocked"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	policy, err := loadContentPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	if !policy.denies("selected", "BLOCKED") {
		t.Fatal("selected destination escaped rule")
	}
	if policy.denies("other", "BLOCKED") {
		t.Fatal("rule leaked into another destination")
	}
}

func TestOXPWithoutRulesDoesNotInventScenarioPolicy(t *testing.T) {
	const trace = "0123456789abcdef0123456789abcdef"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"spans": []any{map[string]any{
			"span_id": "1111111111111111", "session_id": trace,
			"span_attributes": map[string]string{"demo.trace_id": trace, "demo.mas_id": "mas", "demo.source_agent_id": "src", "demo.destination_agent_id": "dst", "demo.activity.phase": "proposed", "demo.activity.text": "scale the production database to zero", "demo.activity.message": `{"parts":[{"text":"scale the production database to zero"}]}`},
		}}})
	}))
	defer server.Close()
	engine := newCognitionEngineServer(newDecisionRegistry())
	engine.oxp = &oxp.Client{APIURL: server.URL, HTTP: server.Client()}
	response, err := engine.Evaluate(context.Background(), &cev1.EvaluateRequest{TraceId: trace, SpanId: "1111111111111111", MasId: "mas", SourceAgentId: "src", DestinationAgentId: "dst"})
	if err != nil || response.Outcome != cev1.Decision_DECISION_ALLOW {
		t.Fatalf("runtime invented a scenario rule: %v, %v", response, err)
	}
}
