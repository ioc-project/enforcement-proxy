// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package authorization_test

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"github.com/google/uuid"
	"google.golang.org/grpc"

	shadi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestEvaluationUsesBoundIdentityAndActivity(t *testing.T) {
	event := support.Request()
	calls := 0
	h, store := support.NewHandler(t, func(_ context.Context, r cf.Request) (req.Action, error) {
		calls++
		if r.MASID != "mas" || r.SourceAgentID != "agent-a" || r.DestinationAgentID != "agent-b" || r.TraceID != event.TraceID || r.SpanID != event.SpanID {
			t.Fatalf("incorrect protected activity: %+v", r)
		}
		if r.Extra[cf.KeyAdapter] != cf.AdapterSHADIVerifier || r.Extra[cf.KeySLIMSessionID] != "" {
			t.Fatalf("incorrect metadata: %+v", r.Extra)
		}
		return req.ActionAllow, nil
	})
	w := support.Serve(h, "/evaluate", event, "spiffe://test/sender")
	var response shadi.Response
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	if w.Code != 200 || response.Decision != "allow" || response.EvaluationID != event.EvaluationID || calls != 1 || len(store.Values) != 1 {
		t.Fatalf("response %d %s calls=%d", w.Code, w.Body, calls)
	}
	r := store.Values[0]
	if r.ID != response.AuthorizationRecordID || r.Authorization.MessageID != event.MessageID || r.Authorization.SendSpanID != event.SendSpanID || r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified {
		t.Fatalf("dishonest authorization: %+v", r)
	}
	if _, err := auditcodec.Validate(r); err != nil {
		t.Fatal(err)
	}
}

func TestNoExplicitAllowNeverPermitsSend(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action req.Action
		err    error
		delay  time.Duration
		status int
	}{
		{"block", req.ActionBlock, nil, 0, 200}, {"modify", req.ActionModify, nil, 0, 503}, {"unknown", req.ActionUnspecified, nil, 0, 503}, {"outage", req.ActionUnspecified, errors.New("unavailable"), 0, 503}, {"late approval", req.ActionAllow, nil, 120 * time.Millisecond, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, store := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) { time.Sleep(tc.delay); return tc.action, tc.err })
			w := support.Serve(h, "/evaluate", support.Request(), "spiffe://test/sender")
			var response shadi.Response
			_ = json.Unmarshal(w.Body.Bytes(), &response)
			if w.Code != tc.status || response.Decision != "deny" || len(store.Values) != 1 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if _, err := auditcodec.Validate(store.Values[0]); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUnregisteredRouteIsAuditedWithoutCF(t *testing.T) {
	h, store := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called")
		return req.ActionAllow, nil
	})
	r := support.Request()
	r.LocalAgent = "receiver"
	r.DestinationDID = "did:key:sender"
	w := support.Serve(h, "/evaluate", r, "spiffe://test/receiver")
	if w.Code != 503 || len(store.Values) != 1 || store.Values[0].DegradationReason != "local_validation" {
		t.Fatalf("%d %s %+v", w.Code, w.Body, store.Values)
	}
}

func TestConcurrentEvaluationsNeverExchangeIDs(t *testing.T) {
	h, store := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := support.Request()
			w := support.Serve(h, "/evaluate", r, "spiffe://test/sender")
			var response shadi.Response
			_ = json.Unmarshal(w.Body.Bytes(), &response)
			if w.Code != 200 || response.EvaluationID != r.EvaluationID {
				t.Errorf("mixed evaluation: %d %s", w.Code, w.Body)
			}
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, r := range store.Values {
		if seen[r.Authorization.EvaluationID] {
			t.Fatal("repeated evaluation identity")
		}
		seen[r.Authorization.EvaluationID] = true
	}
	if len(seen) != 20 {
		t.Fatalf("records=%d", len(seen))
	}
}

func TestSessionIDReachesCFAsRegisteredExtraWhenTheSenderProvidesIt(t *testing.T) {
	for _, tc := range []struct{ name, session string }{{"present", "noa-trip-planner-mas_1234"}, {"absent", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			event := support.Request()
			event.SessionID = tc.session
			h, _ := support.NewHandler(t, func(_ context.Context, r cf.Request) (req.Action, error) {
				got, present := r.Extra[cf.KeyObserveSessionID]
				if got != tc.session || present != (tc.session != "") {
					t.Fatalf("extra %v, want session %q", r.Extra, tc.session)
				}
				return req.ActionAllow, nil
			})
			if w := support.Serve(h, "/evaluate", event, "spiffe://test/sender"); w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
}

func TestMalformedSessionIDCannotReachCF(t *testing.T) {
	h, _ := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called for a malformed session ID")
		return req.ActionAllow, nil
	})
	for name, session := range map[string]string{"control": "a\nb", "oversized": strings.Repeat("x", cf.MaxCorrelationIDLen+1)} {
		t.Run(name, func(t *testing.T) {
			event := support.Request()
			event.SessionID = session
			if w := support.Serve(h, "/evaluate", event, "spiffe://test/sender"); w.Code < 400 {
				t.Fatalf("accepted: %s", w.Body)
			}
		})
	}
}

func TestProductionHandlerRequiresControllerActivation(t *testing.T) {
	core := mediation.Service{CF: support.CFFunc(func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil }), Store: new(support.Records), Capture: mediation.CapturePolicy{MaxBytes: 1024, Redactors: []*regexp.Regexp{regexp.MustCompile(`secret`)}}}
	if _, err := shadi.NewHandler(support.Config(), core, 4096, 100*time.Millisecond); err == nil {
		t.Fatal("production verifier accepted ungated configuration")
	}
}

func TestActivityDecisionDeadlineMalformedCannotReachCF(t *testing.T) {
	h, _ := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called")
		return req.ActionAllow, nil
	})
	for _, deadline := range []any{0, -1, "123", 1.5, nil} {
		data, _ := json.Marshal(support.Request())
		var payload map[string]any
		_ = json.Unmarshal(data, &payload)
		payload["decision_deadline_ms"] = deadline
		if w := support.Serve(h, "/evaluate", payload, "spiffe://test/sender"); w.Code < 400 {
			t.Fatalf("accepted deadline=%v", deadline)
		}
	}
}

func TestBlockAtAuthorizationDeadlineRetainsDegradedReceipt(t *testing.T) {
	h, _ := support.NewHandler(t, func(ctx context.Context, _ cf.Request) (req.Action, error) { <-ctx.Done(); return req.ActionBlock, nil })
	event := support.Request()
	event.ApplicationEvidence = true
	w := support.Serve(h, "/evaluate", event, "spiffe://test/sender")
	var receipt shadi.Response
	_ = json.Unmarshal(w.Body.Bytes(), &receipt)
	if w.Code != 503 || receipt.Decision != "deny" || receipt.ReturnedDisposition != req.ActionBlock || receipt.DegradationReason != "posture=fail_closed trigger=authorization_deadline" || receipt.AuthorizationRecordID == "" {
		t.Fatalf("invalid deadline receipt: %d %s", w.Code, w.Body)
	}
}

func mcpRequest() shadi.Request {
	r := support.Request()
	r.Protocol, r.DestinationDID, r.Destination, r.ToolName = "mcp", "", "test/mas/receiver", "calculate"
	return r
}

func mcpHandler(t *testing.T, client support.CFFunc) (*shadi.Handler, *support.Records) {
	t.Helper()
	c := support.Config()
	c.Routes = append(c.Routes, shadi.Route{Source: "sender", Destination: "receiver", Protocol: "mcp", Tools: []string{"calculate"}})
	store := new(support.Records)
	c.Activation = support.ActivationReference(t)
	h, err := shadi.NewHandler(c, mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 16}}, 4096, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	return h, store
}

func TestMCPAuthorizationUsesBoundSourceLogicalTargetAndToolKind(t *testing.T) {
	calls := 0
	event := mcpRequest()
	event.SessionID, event.EventID = "sdk-session", "sdk-event"
	h, store := mcpHandler(t, func(_ context.Context, r cf.Request) (req.Action, error) {
		calls++
		if r.Extra[cf.KeyObserveSessionID] != event.SessionID || r.Extra[cf.KeyObserveEventID] != event.EventID {
			t.Fatalf("lost SDK references: %+v", r.Extra)
		}
		if r.SourceAgentID != "agent-a" || r.DestinationAgentID != "agent-b" || r.Extra[cf.KeyItemKind] != cf.ItemKindToolCall || r.Extra[cf.KeySLIMDestination] != "test/mas/receiver" || r.Extra[cf.KeySLIMSessionID] != "" {
			t.Fatalf("wrong MCP reference: %+v", r)
		}
		return req.ActionAllow, nil
	})
	w := support.Serve(h, "/evaluate", event, "spiffe://test/sender")
	var response shadi.Response
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	if w.Code != 200 || response.Decision != "allow" || calls != 1 || len(store.Values) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := store.Values[0]
	if r.Protocol != "mcp" || r.ItemKind != "mcp.tool_call" || !strings.HasSuffix(r.Route, "/tools/call/calculate") || r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified {
		t.Fatalf("dishonest MCP auth: %+v", r)
	}
}

func TestMCPInvalidOrUnregisteredToolNeverCallsCF(t *testing.T) {
	for _, change := range []func(*shadi.Request){
		func(r *shadi.Request) { r.ToolName = "other" }, func(r *shadi.Request) { r.ToolName = "*" },
		func(r *shadi.Request) { r.Destination = "test/mas/unknown" }, func(r *shadi.Request) { r.DestinationDID = "did:key:receiver" },
		func(r *shadi.Request) { r.Protocol = "a2a" }, func(r *shadi.Request) { r.LocalAgent = "receiver" },
	} {
		h, _ := mcpHandler(t, func(context.Context, cf.Request) (req.Action, error) {
			t.Error("invalid request reached CF")
			return req.ActionAllow, nil
		})
		r := mcpRequest()
		change(&r)
		if w := support.Serve(h, "/evaluate", r, "spiffe://test/sender"); w.Code < 400 {
			t.Fatalf("accepted %s", w.Body)
		}
	}
	h, _ := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("A2A route accepted MCP")
		return req.ActionAllow, nil
	})
	if w := support.Serve(h, "/evaluate", mcpRequest(), "spiffe://test/sender"); w.Code < 400 {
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
	event := shadi.ObservationRequest{Request: mcpRequest(), RecordID: uuid.NewString(), AuthorizationRecordID: uuid.NewString(), StartedAt: now, CompletedAt: now.Add(time.Second), LatencyMs: 1000, Response: &text, OriginalResponseBytes: int64(len(text))}
	if w := support.Serve(h, "/observations", event, "spiffe://test/sender"); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := store.Values[0]
	if r.Protocol != "mcp" || r.Authorization != nil || r.ResponseObservation.AuthorizationRecordID != event.AuthorizationRecordID || len(r.ResponseObservation.ResponseForm.Body) > 16 {
		t.Fatalf("invalid reply %+v", r)
	}
}

type retiredGate struct {
	support.ActiveGate
	retired bool
}

func (g *retiredGate) CheckCheckpoint(token uint64) error {
	if g.retired {
		return runtimegate.ErrInactive
	}
	return g.ActiveGate.CheckCheckpoint(token)
}

type auditRPC struct {
	cfpb.EnforcementClient
	record *cfpb.AuditRecord
}

func (r *auditRPC) AppendAuditRecord(_ context.Context, in *cfpb.AppendAuditRecordRequest, _ ...grpc.CallOption) (*cfpb.AppendAuditRecordResponse, error) {
	r.record = in.Record
	return &cfpb.AppendAuditRecordResponse{AuditRecordId: in.Record.AuditRecordId}, nil
}
func TestRetiredActivationAfterAllowProducesAppendableAuthorization(t *testing.T) {
	gate := &retiredGate{}
	store := new(support.Records)
	client := support.CFFunc(func(context.Context, cf.Request) (req.Action, error) {
		gate.retired = true
		return req.ActionAllow, nil
	})
	h, err := shadi.NewHandler(support.Config(), mediation.Service{CF: client, Store: store}, 4096, 100*time.Millisecond, shadi.Dependencies{ActivationGate: gate})
	if err != nil {
		t.Fatal(err)
	}
	event := support.Request()
	event.ApplicationEvidence = true
	w := support.Serve(h, "/evaluate", event, "spiffe://test/sender")
	var response shadi.Response
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if w.Code != 503 || response.Decision != "deny" || response.Activation != nil || response.ReturnedDisposition != req.ActionAllow || response.DegradationReason != "activation_expired_or_replaced" || len(store.Values) != 1 {
		t.Fatalf("response %d %s records=%d", w.Code, w.Body, len(store.Values))
	}
	record := store.Values[0]
	rpc := &auditRPC{}
	if err := cf.NewForClient(rpc, time.Second).(cf.AuditClient).AppendAuditRecord(context.Background(), record); err != nil {
		t.Fatalf("append authorization: %v", err)
	}
	if rpc.record == nil || rpc.record.GetAuditRecordId() != response.AuthorizationRecordID || rpc.record.GetAuthorization().GetEvaluationId() != event.EvaluationID || rpc.record.GetReturnedDisposition() != cfpb.DispositionAction_DISPOSITION_ACTION_ALLOW || rpc.record.GetAppliedOutcome() != cfpb.AppliedOutcome_APPLIED_OUTCOME_UNSPECIFIED || rpc.record.GetUpstreamInvocation() != cfpb.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED || rpc.record.GetDegradationReason() != "activation_expired_or_replaced" {
		t.Fatalf("invalid append: %v", rpc.record)
	}
}
