package main

import (
	"os"
	"testing"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
)

// The NOA demo policy is shared by both adapters, so every route either adapter governs must
// be explicitly allowed and nothing else may be.
func TestNOAPolicyCoversBothAdaptersAndOnlyTheirRoutes(t *testing.T) {
	file, err := os.Open("../../../../docker-compose/noa/config/fake-ce/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	p, err := decodePolicy(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source, destination, effect string
	}{
		{"envoy delegation", "noa-moderator", "noa-schedule-agent", "ALLOW"},
		{"envoy tools", "noa-itinerary-agent", "noa-mcp", "ALLOW"},
		{"envoy model", "noa-concierge-agent", "noa-llm", "ALLOW"},
		{"shadi ingress", "noa-caller", "noa-planner", "ALLOW"},
		{"shadi delegation", "noa-moderator", "noa-concierge-agent", "ALLOW"},
		{"caller cannot reach a specialist", "noa-caller", "noa-schedule-agent", "DENY"},
		{"unknown route", "noa-moderator", "noa-planner", "DENY"},
	} {
		got := p.decide(&cev1.EvaluateRequest{SourceAgentId: tc.source, DestinationAgentId: tc.destination})
		if got.Effect != tc.effect {
			t.Errorf("%s: %s -> %s is %s (%s), want %s", tc.name, tc.source, tc.destination, got.Effect, got.ID, tc.effect)
		}
	}
}
