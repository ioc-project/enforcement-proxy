// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package observation_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	shadi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/tests/internal/testsupport"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestResponseCaptureIsLinkedRedactedAndSeparate(t *testing.T) {
	h, store := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("response called CF")
		return req.ActionAllow, nil
	})
	text := "secret response"
	now := time.Now().UTC()
	event := shadi.ObservationRequest{Request: support.Request(), RecordID: uuid.NewString(), AuthorizationRecordID: uuid.NewString(), StartedAt: now, CompletedAt: now.Add(time.Second), LatencyMs: 1000, Response: &text, OriginalResponseBytes: int64(len(text))}
	w := support.Serve(h, "/observations", event, "spiffe://test/sender")
	if w.Code != 202 || len(store.Values) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	r := store.Values[0]
	if r.Authorization != nil || r.ReturnedDisposition != req.ActionUnspecified || r.ResponseObservation.AuthorizationRecordID != event.AuthorizationRecordID || strings.Contains(string(r.ResponseObservation.ResponseForm.Body), "secret") {
		t.Fatalf("invalid reply record: %+v", r)
	}
	event.ErrorCode = "unbounded arbitrary error"
	if w = support.Serve(h, "/observations", event, "spiffe://test/sender"); w.Code != 400 {
		t.Fatalf("invalid error: %d", w.Code)
	}
}

func TestHostReportsAppliedResultWithoutCallingCF(t *testing.T) {
	h, store := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Fatal("application report called CF")
		return req.ActionAllow, nil
	})
	now := time.Now().UTC()
	text := "reply"
	event := map[string]any{}
	raw, _ := json.Marshal(shadi.ObservationRequest{Request: support.Request(), RecordID: uuid.NewString(), AuthorizationRecordID: uuid.NewString(), StartedAt: now, CompletedAt: now, Response: &text, OriginalResponseBytes: int64(len(text))})
	_ = json.Unmarshal(raw, &event)
	event["returned_disposition"] = "allow"
	event["applied_outcome"] = "allowed"
	event["upstream_invocation"] = "completed"
	w := support.Serve(h, "/observations", event, "spiffe://test/sender")
	if w.Code != 202 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	if len(store.Values) != 1 || store.Values[0].AppliedOutcome != req.OutcomeAllowed || store.Values[0].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatalf("records=%+v", store.Values)
	}
}

func TestApplicationReceiptFieldsAreOptInForOlderHosts(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		h, _ := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionBlock, nil })
		event := support.Request()
		event.ApplicationEvidence = enabled
		w := support.Serve(h, "/evaluate", event, "spiffe://test/sender")
		var result map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &result)
		_, present := result["returned_disposition"]
		if w.Code != 200 || present != enabled {
			t.Fatalf("opt-in=%v status=%d body=%s", enabled, w.Code, w.Body)
		}
		if enabled && result["returned_disposition"] != "block" {
			t.Fatalf("wrong receipt: %s", w.Body)
		}
	}
}
