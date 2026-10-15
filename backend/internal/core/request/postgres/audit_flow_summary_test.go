package postgres

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestAuditFlowSummaryPreservesEndpointRoles(t *testing.T) {
	row := auditFlowRow{
		Sources:      json.RawMessage(`["planner","executor","planner",""]`),
		Destinations: json.RawMessage(`["tool","executor","tool",null]`),
	}
	summary := row.summary()
	if !reflect.DeepEqual(summary.SourceAgentIDs, []string{"executor", "planner"}) {
		t.Fatalf("sources = %v", summary.SourceAgentIDs)
	}
	if !reflect.DeepEqual(summary.DestinationAgentIDs, []string{"executor", "tool"}) {
		t.Fatalf("destinations = %v", summary.DestinationAgentIDs)
	}
	if !reflect.DeepEqual(summary.AgentIDs, []string{"executor", "planner", "tool"}) {
		t.Fatalf("agents = %v", summary.AgentIDs)
	}
}
