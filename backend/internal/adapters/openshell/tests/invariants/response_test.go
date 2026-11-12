// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package invariants_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	openshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/correlation"
	responsemetrics "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/diagnostics"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type responseFixture struct {
	grpc.ServerStream
	ctx      context.Context
	events   []*pb.HttpResponseEvent
	sent     []*pb.HttpResponseEventResult
	heldOpen bool
}

func (s *responseFixture) Context() context.Context { return s.ctx }

func (s *responseFixture) Send(result *pb.HttpResponseEventResult) error {
	s.sent = append(s.sent, result)
	return nil
}

func (s *responseFixture) Recv() (*pb.HttpResponseEvent, error) {
	if len(s.events) == 0 {
		if s.heldOpen {
			return nil, errors.New("unexpected read from held-open control stream")
		}
		return nil, io.EOF
	}
	event := s.events[0]
	s.events = s.events[1:]
	return event, nil
}

func TestUnlinkedControlStreamsAndCaptureOverflowPassWithoutObservation(t *testing.T) {
	h, store, key, state := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	business := state.config.Sandboxes[0].Routes[0]
	control := business
	control.Protocol, control.Control, control.Method = "mcp", true, "GET"
	state.config.Sandboxes[0].Routes = append(state.config.Sandboxes[0].Routes, control)
	for i := 0; i < state.responses.Capacity()+1; i++ {
		in := request(fmt.Sprintf("control-%d", i))
		in.Target.Method = "GET"
		in.Body = nil
		if result, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || result.ReasonCode != "protocol_control" {
			t.Fatal("control request not admitted", result, err)
		}
		stream := &responseFixture{ctx: authContext(key), heldOpen: true, events: []*pb.HttpResponseEvent{
			{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 200,
				MaxPayloadBytes: 4096, PermittedBodyModes: []pb.HttpResponseBodyMode{pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES}}}},
		}}
		if err := h.Evaluate(stream); err != nil || len(stream.sent) != 1 || stream.sent[0].GetPreflightResult().GetSkip() == nil || state.responses.InUse() != 0 {
			t.Fatal("unlinked SSE control acquired capture capacity or awaited its body", err)
		}
	}
	if len(store.all()) != 0 {
		t.Fatal("unlinked control fabricated an execution observation")
	}
	if state.diagnostics.Count(responsemetrics.Unlinked) != 0 || state.diagnostics.Count(responsemetrics.ControlSkip) != uint64(state.responses.Capacity()+1) {
		t.Fatal("intentional control skips counted as observation loss")
	}
	in := request("business")
	if _, err := h.EvaluateHttpRequest(authContext(key), in); err != nil {
		t.Fatal(err)
	}
	for range state.responses.Capacity() {
		state.responses.TryAcquire()
	}
	stream := &responseFixture{ctx: authContext(key), heldOpen: true, events: []*pb.HttpResponseEvent{
		{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 200,
			MaxPayloadBytes: 4096, PermittedBodyModes: []pb.HttpResponseBodyMode{pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES}}}},
	}}
	if err := h.Evaluate(stream); err != nil || len(stream.sent) != 1 || stream.sent[0].GetPreflightResult().GetSkip() == nil || len(store.all()) != 1 {
		t.Fatal("best-effort capture overflow failed a response or fabricated completion", err)
	}
	if state.diagnostics.Count(responsemetrics.CapacityFull) != 1 {
		t.Fatal("capture saturation has no diagnostic")
	}
}

func TestHeadersOnlyResponseAndIndependentCapacity(t *testing.T) {
	h, store, key, state := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	in := request("headers-only")
	// An occupied response pool cannot prevent a new authorization.
	for range state.responses.Capacity() {
		state.responses.TryAcquire()
	}
	if result, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || result.Decision != pb.Decision_DECISION_ALLOW {
		t.Fatal(result, err)
	}
	for range state.responses.Capacity() {
		state.responses.Release()
	}
	// Equally, occupied authorization slots cannot drop an observed response.
	for range state.requests.Capacity() {
		state.requests.TryAcquire()
	}
	stream := &responseFixture{ctx: authContext(key), events: []*pb.HttpResponseEvent{
		{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 204, PermittedBodyModes: []pb.HttpResponseBodyMode{pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_HEADERS_ONLY}}}},
		{Event: &pb.HttpResponseEvent_SessionEnd{SessionEnd: &pb.MiddlewareSessionEnd{Reason: pb.MiddlewareSessionEndReason_MIDDLEWARE_SESSION_END_REASON_NORMAL}}},
	}}
	if err := h.Evaluate(stream); err != nil {
		t.Fatal(err)
	}
	rows := store.all()
	if len(rows) != 2 || rows[1].MiddlewareResponseObservation.StreamComplete || rows[1].MiddlewareResponseObservation.BodyObserved {
		t.Fatal("headers-only observation claimed body completion")
	}
	if _, err := auditcodec.Validate(rows[1]); err != nil {
		t.Fatal(err)
	}
}

func TestRepeatedRequestIDRemainsAmbiguous(t *testing.T) {
	h, _, key, state := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	for range 3 {
		if _, err := h.EvaluateHttpRequest(authContext(key), request("same-id")); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, linked := state.correlations.Take("sandbox", "same-id"); linked {
			t.Fatal("ambiguous response linked")
		}
	}
	if _, err := h.EvaluateHttpRequest(authContext(key), request("same-id")); err != nil {
		t.Fatal(err)
	}
	if _, linked := state.correlations.Take("sandbox", "same-id"); linked {
		t.Fatal("reuse cleared ambiguity marker")
	}
}

func TestResponseDiagnosticsAreReasonSpecificBoundedAndConcurrent(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	var diagnostics responsemetrics.Counter
	now := time.Now()
	var workers sync.WaitGroup
	for range 100 {
		workers.Add(1)
		go func() { defer workers.Done(); diagnostics.AddAt(responsemetrics.Unlinked, now) }()
	}
	workers.Wait()
	diagnostics.AddAt(responsemetrics.CapacityFull, now)
	diagnostics.AddAt(responsemetrics.Unlinked, now.Add(30*time.Second))
	diagnostics.AddAt(responsemetrics.ControlSkip, now)
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 4 || diagnostics.Count(responsemetrics.Unlinked) != 101 {
		t.Fatal("lost counts or unbounded logging", output.String())
	}
	for i, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		if i == 2 && (entry["reason"] != "correlation_missing" || entry["total"] != float64(101)) {
			t.Fatal(entry)
		}
		if i == 3 && (entry["stage"] != "response.control_skipped" || entry["level"] != "DEBUG") {
			t.Fatal(entry)
		}
	}
}

func TestResponseCorrelationLossesHaveDistinctDiagnostics(t *testing.T) {
	_, _, _, state := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	item := func(id string) correlation.Entry {
		return correlation.Entry{Context: req.MiddlewareContext{SandboxID: "sandbox", RequestID: id}, Expires: time.Now().Add(time.Minute)}
	}
	expired := item("expired")
	expired.Expires = time.Now().Add(-time.Second)
	state.correlations.Retain(expired)
	state.correlations.Retain(item("duplicate")) // Lazy expiry sweep.
	state.correlations.Retain(item("duplicate"))
	if _, ok := state.correlations.Take("sandbox", "duplicate"); ok {
		t.Fatal("ambiguous correlation accepted")
	}
	state.correlations.Take("sandbox", "absent")
	for state.correlations.Len() < 1024 {
		state.correlations.Retain(item(string(rune(state.correlations.Len()))))
	}
	state.correlations.Retain(item("overflow"))
	for _, reason := range []responsemetrics.Reason{responsemetrics.Expired, responsemetrics.Ambiguous, responsemetrics.Unlinked, responsemetrics.CorrelationFull} {
		if state.diagnostics.Count(reason) == 0 {
			t.Fatal("missing diagnostic", reason.String())
		}
	}
	// Expiry discovered by a response rather than a subsequent request is visible too.
	callback := correlation.New(state.diagnostics)
	callback.Retain(expired)
	callback.Take("sandbox", "expired")
	if state.diagnostics.Count(responsemetrics.Expired) != 2 {
		t.Fatal("callback expiry not counted")
	}
}

func TestResponseControlPOSTIsSkippedButBusinessMismatchIsDiagnosed(t *testing.T) {
	h, store, key, state := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	control := state.config.Sandboxes[0].Routes[0]
	control.Protocol, control.Control, control.JSONRPCMethods = "mcp", true, []string{"initialize"}
	control.ItemKind = "tool_call"
	business := control
	business.Control, business.JSONRPCMethods, business.ActivityContext = false, []string{"tools/call"}, "http"
	state.config.Sandboxes[0].Routes = []openshell.Route{control, business}
	for _, controlCall := range []bool{true, false} {
		in := request("call")
		in.Body = []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`)
		if controlCall {
			in.Body = []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
		}
		if result, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || result.Decision != pb.Decision_DECISION_ALLOW {
			t.Fatal(result, err)
		}
		if !controlCall {
			in.Target.Path = "/different"
		}
		stream := &responseFixture{ctx: authContext(key), heldOpen: true, events: []*pb.HttpResponseEvent{
			{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 200}}},
		}}
		err := h.Evaluate(stream)
		if controlCall && (err != nil || stream.sent[0].GetPreflightResult().GetSkip() == nil) {
			t.Fatal("POST control not skipped", err)
		}
		if !controlCall && err == nil {
			t.Fatal("target mismatch accepted")
		}
	}
	if len(store.all()) != 1 || state.diagnostics.Count(responsemetrics.ControlSkip) != 1 || state.diagnostics.Count(responsemetrics.TargetMismatch) != 1 || state.diagnostics.Count(responsemetrics.Unlinked) != 0 {
		t.Fatal("control and loss conflated")
	}
}
