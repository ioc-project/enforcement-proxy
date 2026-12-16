// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
)

const declaredIdentities = `mas_id: mas-canonical
workloads:
  - workload_ref: compose:travel-prod/service:planner-api
    kind: agent
    agent_id: agent-canonical
  - workload_ref: compose:travel-prod/service:tools-api
    kind: mcp_server
    mcp_server_id: mcp-canonical
`

func TestDecodeIdentityPreservesCanonicalIDsAndDefaultsWorkspace(t *testing.T) {
	got, err := declaration.DecodeIdentity(strings.NewReader(declaredIdentities))
	if err != nil {
		t.Fatal(err)
	}
	want := declaration.IdentityConfig{Workspace: "default", MASID: "mas-canonical", Workloads: []declaration.WorkloadIdentity{
		{Reference: "compose:travel-prod/service:planner-api", Kind: declaration.AgentResource, AgentID: "agent-canonical"},
		{Reference: "compose:travel-prod/service:tools-api", Kind: declaration.MCPResource, MCPServerID: "mcp-canonical"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestDecodeIdentityRejectsAmbiguousOrPartialInput(t *testing.T) {
	cases := map[string]string{
		"missing MAS":             strings.Replace(declaredIdentities, "mas_id: mas-canonical\n", "", 1),
		"another workspace":       "workspace: another\n" + declaredIdentities,
		"unknown setting":         "cfn_url: https://registry.invalid\n" + declaredIdentities,
		"numeric ID":              strings.Replace(declaredIdentities, "mas-canonical", "123", 1),
		"padded ID":               strings.Replace(declaredIdentities, "mas-canonical", "' mas-canonical '", 1),
		"blank ID":                strings.Replace(declaredIdentities, "agent-canonical", "'   '", 1),
		"wrong kind":              strings.Replace(declaredIdentities, "kind: agent", "kind: unknown", 1),
		"wrong ID field":          strings.Replace(declaredIdentities, "agent_id:", "mcp_server_id:", 1),
		"two ID fields":           strings.Replace(declaredIdentities, "agent_id: agent-canonical", "agent_id: agent-canonical\n    mcp_server_id: another", 1),
		"duplicate YAML field":    "mas_id: other\n" + declaredIdentities,
		"second document":         declaredIdentities + "---\nmas_id: other\nworkloads: []\n",
		"omitted workloads":       "mas_id: mas-canonical\n",
		"null workloads":          "mas_id: mas-canonical\nworkloads: null\n",
		"null document":           "null",
		"plain name selector":     strings.Replace(declaredIdentities, "compose:travel-prod/service:planner-api", "planner-api", 1),
		"duplicate reference":     strings.Replace(declaredIdentities, "compose:travel-prod/service:tools-api", "compose:travel-prod/service:planner-api", 1),
		"duplicate logical agent": declaredIdentities + "  - workload_ref: compose:travel-prod/service:other\n    kind: agent\n    agent_id: agent-canonical\n",
	}
	cases["empty other ID field"] = strings.Replace(declaredIdentities, "agent_id: agent-canonical", "agent_id: agent-canonical\n    mcp_server_id: ''", 1)
	cases["explicit empty workspace"] = "workspace: ''\n" + declaredIdentities
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := declaration.DecodeIdentity(strings.NewReader(raw))
			if err == nil || !reflect.DeepEqual(got, declaration.IdentityConfig{}) {
				t.Fatalf("invalid input produced usable config: %#v, err %v", got, err)
			}
		})
	}
}

func TestIdentityRevisionIgnoresOrderingButChangesWithExplicitIDs(t *testing.T) {
	config, err := declaration.DecodeIdentity(strings.NewReader(declaredIdentities))
	if err != nil {
		t.Fatal(err)
	}
	original := append([]declaration.WorkloadIdentity(nil), config.Workloads...)
	first, err := config.Revision()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(config.Workloads, original) {
		t.Fatal("revision mutated caller input")
	}
	config.Workloads[0], config.Workloads[1] = config.Workloads[1], config.Workloads[0]
	reordered, err := config.Revision()
	if err != nil || reordered != first {
		t.Fatalf("ordering changed identity revision: %v", err)
	}
	config.Workloads[1].AgentID = "replacement-id"
	replaced, err := config.Revision()
	if err != nil || replaced == first {
		t.Fatalf("identity replacement did not change revision: %v", err)
	}
}

func TestIdentityExplicitEmptyWorkloadsRepresentsRemoval(t *testing.T) {
	config, err := declaration.DecodeIdentity(strings.NewReader("mas_id: existing-mas\nworkloads: []\n"))
	if err != nil || config.Workloads == nil || len(config.Workloads) != 0 {
		t.Fatalf("explicit removal must be valid: %#v, %v", config, err)
	}
}

func TestDecodeIdentityBoundsInputAndPreservesReadFailure(t *testing.T) {
	if _, err := declaration.DecodeIdentity(strings.NewReader(strings.Repeat(" ", 1024*1024+1))); err == nil {
		t.Fatal("oversized input accepted")
	}
	cause := errors.New("configuration read unavailable")
	if _, err := declaration.DecodeIdentity(failedReader{cause}); !errors.Is(err, cause) {
		t.Fatalf("lost read failure: %v", err)
	}
}

func TestExternalDestinationIsExplicitAndCannotReuseACallerIdentity(t *testing.T) {
	input := declaredIdentities + "external_destinations:\n  - setting: AI_GATEWAY_BASE_URL\n    agent_id: provider-canonical\n"
	config, err := declaration.DecodeIdentity(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(config.ExternalDestinations) != 1 || config.ExternalDestinations[0].AgentID != "provider-canonical" {
		t.Fatalf("missing declared provider identity: %#v", config)
	}
	for _, invalid := range []string{
		strings.Replace(input, "provider-canonical", "agent-canonical", 1),
		strings.Replace(input, "AI_GATEWAY_BASE_URL", "SECRET_TOKEN", 1),
		input + "  - setting: AI_GATEWAY_BASE_URL\n    agent_id: different-provider\n",
	} {
		if _, err := declaration.DecodeIdentity(strings.NewReader(invalid)); err == nil {
			t.Fatal("ambiguous external identity accepted")
		}
	}
}

type failedReader struct{ err error }

func (r failedReader) Read([]byte) (int, error) { return 0, r.err }

const sharedAgents = `mas_id: radar-id
workloads:
  - workload_ref: compose:radar/service:app
    kind: agent
    agent_ids: {supervisor: id-1, researcher: id-2, analyst: id-3}
`

func TestSharedAgentRevisionAndBinding(t *testing.T) {
	cfg, err := declaration.DecodeIdentity(strings.NewReader(sharedAgents))
	if err != nil {
		t.Fatal(err)
	}
	rev, err := cfg.Revision()
	if err != nil || rev != "85cf63f1ad13dabad463735cdcb70235dfd77d4af7893ca39a33ac52b7a0100b" {
		t.Fatalf("CLI revision differs: %s %v", rev, err)
	}
	bound, err := declaration.Bind(cfg, declaration.Scope{Installation: "demo", Platform: "docker", Owner: "radar"}, []declaration.ObservedWorkload{{Reference: cfg.Workloads[0].Reference, OwnerUID: "physical"}})
	if err != nil {
		t.Fatal(err)
	}
	workload := bound.Workloads[0]
	if workload.ID != "" || workload.Environment["AGENT_ID"] != "" || len(workload.AgentIDs) != 3 || workload.OwnerUID != "physical" {
		t.Fatalf("invalid binding %#v", workload)
	}
	cfg.Workloads[0].AgentIDs["analyst"] = "other"
	next, err := cfg.Revision()
	if err != nil || next == rev || workload.AgentIDs["analyst"] != "id-3" {
		t.Fatal("binding snapshot must be independent")
	}
}

func TestRejectAmbiguousSharedAgents(t *testing.T) {
	for _, raw := range []string{
		strings.Replace(sharedAgents, "analyst:", "researcher:", 1),
		strings.Replace(sharedAgents, "id-3", "id-1", 1),
		strings.Replace(sharedAgents, "analyst:", "../analyst:", 1),
		strings.Replace(sharedAgents, "agent_ids:", "agent_id: fallback\n    agent_ids:", 1),
		strings.Replace(sharedAgents, "agent_ids:", "mcp_server_id: mcp\n    agent_ids:", 1),
		strings.Replace(sharedAgents, "kind: agent", "kind: mcp_server", 1),
		strings.Replace(sharedAgents, "compose:radar/service:app", "kubernetes:radar/Deployment:app", 1),
		strings.Replace(sharedAgents, "id-3", "123", 1),
		strings.Replace(sharedAgents, "supervisor: id-1, researcher: id-2, ", "", 1),
		sharedAgents + "  - {workload_ref: 'compose:radar/service:worker', kind: agent, agent_id: id-2}\n",
		sharedAgents + "external_destinations: [{setting: OPENAI_BASE_URL, agent_id: id-1}]\n",
	} {
		if _, err := declaration.DecodeIdentity(strings.NewReader(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
