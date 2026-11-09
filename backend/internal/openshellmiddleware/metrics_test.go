// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshellmiddleware

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestResponseDiagnosticsAreReasonSpecificBoundedAndConcurrent(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	var diagnostics responseDiagnostics
	now := time.Now()
	var workers sync.WaitGroup
	for range 100 {
		workers.Add(1)
		go func() { defer workers.Done(); diagnostics.addAt(responseUnlinked, now) }()
	}
	workers.Wait()
	diagnostics.addAt(responseCapacityFull, now)
	diagnostics.addAt(responseUnlinked, now.Add(30*time.Second))
	diagnostics.addAt(responseControlSkip, now)
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 4 || diagnostics.totals[responseUnlinked] != 101 {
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
	h, _, _, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	item := func(id string) pending {
		return pending{context: req.MiddlewareContext{SandboxID: "sandbox", RequestID: id}, expires: time.Now().Add(time.Minute)}
	}
	expired := item("expired")
	expired.expires = time.Now().Add(-time.Second)
	h.retain(expired)
	h.retain(item("duplicate")) // Lazy expiry sweep.
	h.retain(item("duplicate"))
	if _, ok := h.take("sandbox", "duplicate"); ok {
		t.Fatal("ambiguous correlation accepted")
	}
	h.take("sandbox", "absent")
	for len(h.pending) < 1024 {
		h.retain(item(string(rune(len(h.pending)))))
	}
	h.retain(item("overflow"))
	for _, reason := range []responseDiagnostic{responseExpired, responseAmbiguous, responseUnlinked, responseCorrelationFull} {
		if h.responseDiagnostics.totals[reason] == 0 {
			t.Fatal("missing diagnostic", responseReasons[reason])
		}
	}
	// Expiry discovered by a response rather than a subsequent request is visible too.
	h.pending["sandbox|expired"] = expired
	h.take("sandbox", "expired")
	if h.responseDiagnostics.totals[responseExpired] != 2 {
		t.Fatal("callback expiry not counted")
	}
}

func TestResponseControlPOSTIsSkippedButBusinessMismatchIsDiagnosed(t *testing.T) {
	h, store, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	control := h.config.Sandboxes[0].Routes[0]
	control.Protocol, control.Control, control.JSONRPCMethods = "mcp", true, []string{"initialize"}
	control.ItemKind = "tool_call"
	business := control
	business.Control, business.JSONRPCMethods, business.ActivityContext = false, []string{"tools/call"}, "http"
	h.config.Sandboxes[0].Routes = []Route{control, business}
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
	if len(store.all()) != 1 || h.responseDiagnostics.totals[responseControlSkip] != 1 || h.responseDiagnostics.totals[responseTargetMismatch] != 1 || h.responseDiagnostics.totals[responseUnlinked] != 0 {
		t.Fatal("control and loss conflated")
	}
}
