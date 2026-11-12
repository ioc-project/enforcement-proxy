// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package invariants_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	openshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestNonAllowAndLateApprovalFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action req.Action
		err    error
		delay  time.Duration
	}{{"block", req.ActionBlock, nil, 0}, {"modify", req.ActionModify, nil, 0}, {"inject", req.ActionInject, nil, 0}, {"unavailable", req.ActionUnspecified, status.Error(codes.Unavailable, "down"), 0}, {"late", req.ActionAllow, nil, 60 * time.Millisecond}} {
		t.Run(tc.name, func(t *testing.T) {
			h, store, key, state := fixture(t, func(context.Context, cf.Request) (req.Action, error) { time.Sleep(tc.delay); return tc.action, tc.err })
			result, err := h.EvaluateHttpRequest(authContext(key), request("id"))
			if err != nil || result.Decision != pb.Decision_DECISION_DENY || state.correlations.Len() != 0 {
				t.Fatalf("failed open: %+v %v", result, err)
			}
			if _, err := auditcodec.Validate(store.all()[0]); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInvalidCarrierRouteLimitAndCapacity(t *testing.T) {
	for _, tc := range []string{"missing", "duplicate", "malformed", "target", "body", "capacity", "deadline", "phase", "inactive", "canceled", "target control character"} {
		t.Run(tc, func(t *testing.T) {
			calls := 0
			h, store, key, gate := fixture(t, func(context.Context, cf.Request) (req.Action, error) { calls++; return req.ActionAllow, nil })
			in := request("id")
			ctx := authContext(key)
			switch tc {
			case "missing":
				in.Headers = in.Headers[1:]
			case "duplicate":
				in.Headers = append(in.Headers, in.Headers[0])
			case "malformed":
				in.Headers[0].Value = "bad"
			case "target":
				in.Target.Host = "other.example"
			case "target control character":
				in.Target.Path = "/bad\npath"
			case "body":
				in.Body = make([]byte, 4097)
			case "capacity":
				for i := 0; i < gate.requests.Capacity(); i++ {
					gate.requests.TryAcquire()
				}
			case "deadline":
				in.Headers = append(in.Headers, &pb.HttpHeader{Name: "x-ioc-decision-deadline-ms", Value: "1"})
			case "phase":
				in.Phase = pb.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_UNSPECIFIED
			case "inactive":
				gate.revoked.Store(true)
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := h.EvaluateHttpRequest(ctx, in)
			if err == nil && out.Decision == pb.Decision_DECISION_ALLOW {
				t.Fatal("invalid request allowed")
			}
			if calls != 0 {
				t.Fatal("invalid request reached CF")
			}
			rows := store.all()
			if len(rows) != 1 || rows[0].MiddlewareAuthorization == nil || rows[0].DegradationReason != "local_validation" || rows[0].ReturnedDisposition != req.ActionUnspecified || rows[0].AppliedOutcome != req.OutcomeUnspecified || rows[0].UpstreamInvocation != req.UpstreamUnspecified {
				t.Fatalf("missing or dishonest local rejection: %+v", rows)
			}
			if _, err := auditcodec.Validate(rows[0]); err != nil {
				t.Fatal(err)
			}
			if (tc == "body" || tc == "capacity" || tc == "inactive" || tc == "canceled" || tc == "deadline" || tc == "phase") && len(rows[0].SubmittedForm.Body) != 0 {
				t.Fatal("early admission failure captured a rejected body")
			}
		})
	}
}

func TestLeaseRevocationWhileCFIsHeld(t *testing.T) {
	var gate *activeGate
	h, _, key, g := fixture(t, func(context.Context, cf.Request) (req.Action, error) {
		gate.revoked.Store(true)
		return req.ActionAllow, nil
	})
	gate = g
	result, err := h.EvaluateHttpRequest(authContext(key), request("id"))
	if err != nil || result.Decision != pb.Decision_DECISION_DENY {
		t.Fatal(result, err)
	}
}

func TestNativeA2AAndMCPReferenceAndControl(t *testing.T) {
	for _, protocol := range []string{"a2a", "mcp"} {
		t.Run(protocol, func(t *testing.T) {
			calls := 0
			h, _, key, state := fixture(t, func(_ context.Context, r cf.Request) (req.Action, error) {
				calls++
				if r.SpanID != "2222222222222222" || r.Extra[cf.KeyObserveEventID] != "event-1" {
					t.Fatal("transport span replaced native activity", r)
				}
				return req.ActionAllow, nil
			})
			r := &state.config.Sandboxes[0].Routes[0]
			r.Protocol = protocol
			r.ActivityContext = protocol + "_observe"
			in := request("id")
			parent := "00-0123456789abcdef0123456789abcdef-2222222222222222-01"
			if protocol == "a2a" {
				in.Body = []byte(fmt.Sprintf(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":%q,"event.id":"event-1"}}}}`, parent))
			} else {
				r.ItemKind = "tool_call"
				r.JSONRPCMethods = []string{"tools/call"}
				in.Body = []byte(fmt.Sprintf(`{"method":"tools/call","id":1,"params":{"name":"tool","_meta":{"traceparent":%q,"event.id":"event-1"}}}`, parent))
			}
			out, err := h.EvaluateHttpRequest(authContext(key), in)
			if err != nil || out.Decision != pb.Decision_DECISION_ALLOW || calls != 1 {
				t.Fatal(out, err)
			}
			if protocol == "mcp" {
				control := *r
				control.Control = true
				control.JSONRPCMethods = []string{"initialize"}
				state.config.Sandboxes[0].Routes = append(state.config.Sandboxes[0].Routes, control)
				in.Context.RequestId = "control"
				in.Body = []byte(`{"method":"initialize"}`)
				out, err = h.EvaluateHttpRequest(authContext(key), in)
				if err != nil || out.ReasonCode != "protocol_control" || calls != 1 {
					t.Fatal(out, err)
				}
			}
		})
	}
}

func TestMCPDiscoveryBeforeBusinessActivation(t *testing.T) {
	calls := 0
	h, store, key, gate := fixture(t, func(context.Context, cf.Request) (req.Action, error) {
		calls++
		return req.ActionAllow, nil
	})
	gate.revoked.Store(true)
	control := gate.config.Sandboxes[0].Routes[0]
	control.Protocol, control.ItemKind, control.ActivityContext = "mcp", "tool_call", "mcp_observe"
	control.Control = true
	control.JSONRPCMethods = []string{"server/discover", "initialize", "notifications/initialized", "tools/list", "ping"}
	business := control
	business.Control, business.JSONRPCMethods = false, []string{"tools/call"}
	gate.config.Sandboxes[0].Routes = []openshell.Route{control, business}
	if err := gate.config.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, method := range control.JSONRPCMethods {
		in := request(method)
		in.Body = []byte(fmt.Sprintf(`{"method":%q}`, method))
		out, err := h.EvaluateHttpRequest(authContext(key), in)
		if err != nil || out.Decision != pb.Decision_DECISION_ALLOW || out.ReasonCode != "protocol_control" {
			t.Fatal("registered discovery could not initialize before readiness", out, err)
		}
	}
	for _, method := range []string{"GET", "DELETE"} {
		transport := control
		transport.Method, transport.JSONRPCMethods = method, nil
		gate.config.Sandboxes[0].Routes = append(gate.config.Sandboxes[0].Routes, transport)
		if err := gate.config.Validate(); err != nil {
			t.Fatal(err)
		}
		in := request(method)
		in.Target.Method, in.Body = method, nil
		out, err := h.EvaluateHttpRequest(authContext(key), in)
		if err != nil || out.Decision != pb.Decision_DECISION_ALLOW || out.ReasonCode != "protocol_control" {
			t.Fatal("registered stream/session control rejected", out, err)
		}
		in.Body = []byte(`{"method":"tools/call"}`)
		if out, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || out.Decision != pb.Decision_DECISION_DENY || calls != 0 {
			t.Fatal("message-bearing control request bypassed authorization", out, err)
		}
	}
	if calls != 0 || len(store.all()) != 2 {
		t.Fatal("discovery was represented as a CF authorization")
	}
	in := request("business")
	in.Body = []byte(`{"method":"tools/call"}`)
	if _, err := h.EvaluateHttpRequest(authContext(key), in); status.Code(err) != codes.Unavailable || calls != 0 {
		t.Fatal("inactive business request bypassed activation", err, calls)
	}
	in.Body = []byte(`{"method":"initialize"}`)
	ctx, cancel := context.WithCancel(authContext(key))
	cancel()
	if _, err := h.EvaluateHttpRequest(ctx, in); status.Code(err) != codes.DeadlineExceeded {
		t.Fatal("canceled discovery was admitted", err)
	}
	if _, err := h.EvaluateHttpRequest(context.Background(), in); status.Code(err) != codes.Unauthenticated {
		t.Fatal("discovery bypassed authentication", err)
	}
	in.Target.Host = "unregistered.example"
	if out, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || out.Decision != pb.Decision_DECISION_DENY {
		t.Fatal("discovery bypassed its exact route", out, err)
	}
}
