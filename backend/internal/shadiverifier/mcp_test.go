package shadiverifier

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/google/uuid"
)

func mcpRequest() Request {
	r := testRequest()
	r.Protocol, r.DestinationDID, r.Destination, r.ToolName = "mcp", "", "test/mas/receiver", "calculate"
	return r
}

func mcpHandler(t *testing.T, client cfFunc) (*Handler, *records) {
	t.Helper()
	c := testConfig()
	c.Routes = append(c.Routes, Route{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"calculate"}})
	store := new(records)
	h, err := NewHandler(c, mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 16}}, 4096, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	return h, store
}

func TestMCPAuthorizationUsesBoundSourceLogicalTargetAndToolKind(t *testing.T) {
	calls := 0
	event := mcpRequest()
	event.SessionID, event.EventID, event.PrecallEventID = "sdk-session", "sdk-event", "sdk-pre-call"
	h, store := mcpHandler(t, func(_ context.Context, r cf.Request) (req.Action, error) {
		calls++
		if r.Extra[cf.KeyObserveSessionID] != event.SessionID || r.Extra[cf.KeyObserveEventID] != event.EventID || r.Extra[cf.KeyObservePreCallEventID] != event.PrecallEventID {
			t.Fatalf("lost SDK references: %+v", r.Extra)
		}
		if r.SourceAgentID != "agent-a" || r.DestinationAgentID != "agent-b" || r.Extra[cf.KeyItemKind] != cf.ItemKindToolCall || r.Extra[cf.KeySLIMDestination] != "test/mas/receiver" || r.Extra[cf.KeySLIMSessionID] != "" {
			t.Fatalf("wrong MCP reference: %+v", r)
		}
		return req.ActionAllow, nil
	})
	w := serve(h, "/evaluate", event, "spiffe://test/sender")
	var response Response
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	if w.Code != 200 || response.Decision != "allow" || calls != 1 || len(store.values) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := store.values[0]
	if r.Protocol != "mcp" || r.ItemKind != "mcp.tool_call" || !strings.HasSuffix(r.Route, "/tools/call/calculate") || r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified {
		t.Fatalf("dishonest MCP auth: %+v", r)
	}
}

func TestMCPInvalidOrUnregisteredToolNeverCallsCF(t *testing.T) {
	for _, change := range []func(*Request){
		func(r *Request) { r.ToolName = "other" }, func(r *Request) { r.ToolName = "*" },
		func(r *Request) { r.Destination = "test/mas/unknown" }, func(r *Request) { r.DestinationDID = "did:key:receiver" },
		func(r *Request) { r.Protocol = "a2a" }, func(r *Request) { r.LocalAgent = "receiver" },
	} {
		h, _ := mcpHandler(t, func(context.Context, cf.Request) (req.Action, error) {
			t.Error("invalid request reached CF")
			return req.ActionAllow, nil
		})
		r := mcpRequest()
		change(&r)
		if w := serve(h, "/evaluate", r, "spiffe://test/sender"); w.Code < 400 {
			t.Fatalf("accepted %s", w.Body)
		}
	}
	h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("A2A route accepted MCP")
		return req.ActionAllow, nil
	})
	if w := serve(h, "/evaluate", mcpRequest(), "spiffe://test/sender"); w.Code < 400 {
		t.Fatal("MCP reused A2A grant")
	}
}

func TestMCPResponseUsesExistingLinkedCaptureWithoutAnotherDecision(t *testing.T) {
	h, store := mcpHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("reply called CF")
		return req.ActionAllow, nil
	})
	text := strings.Repeat("reply", 20)
	now := time.Now().UTC()
	event := ObservationRequest{Request: mcpRequest(), RecordID: uuid.NewString(), AuthorizationRecordID: uuid.NewString(), StartedAt: now, CompletedAt: now.Add(time.Second), LatencyMs: 1000, Response: &text, OriginalResponseBytes: int64(len(text))}
	if w := serve(h, "/observations", event, "spiffe://test/sender"); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := store.values[0]
	if r.Protocol != "mcp" || r.Authorization != nil || r.ResponseObservation.AuthorizationRecordID != event.AuthorizationRecordID || len(r.ResponseObservation.ResponseForm.Body) > 16 {
		t.Fatalf("invalid reply %+v", r)
	}
}

func TestMCPRouteConfigRequiresExplicitBoundedTools(t *testing.T) {
	for _, route := range []Route{
		{Source: "sender", Destination: "receiver", Protocol: "mcp"},
		{Source: "sender", Destination: "receiver", Protocol: "other", Tools: []string{"calculate"}},
		{Source: "sender", Destination: "receiver", Tools: []string{"calculate"}},
		{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"*"}},
		{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"calculate", "calculate"}},
	} {
		c := testConfig()
		c.Routes = append(c.Routes, route)
		if c.Validate() == nil {
			t.Fatalf("accepted %+v", route)
		}
	}
}
