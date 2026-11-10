// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package invariants_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/admission"
	shadi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestInvalidRequestsCannotReachCF(t *testing.T) {
	h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called for invalid request")
		return req.ActionAllow, nil
	})
	for _, tc := range []struct {
		name, identity string
		change         func(*shadi.Request)
	}{
		{"no cert", "", func(*shadi.Request) {}}, {"unregistered cert", "spiffe://test/outsider", func(*shadi.Request) {}}, {"spoof source", "spiffe://test/sender", func(r *shadi.Request) { r.LocalAgent = "receiver" }}, {"spoof destination", "spiffe://test/sender", func(r *shadi.Request) { r.DestinationDID = "did:key:other" }}, {"receiver gate", "spiffe://test/sender", func(r *shadi.Request) { r.Point = "receiver" }}, {"bad activity", "spiffe://test/sender", func(r *shadi.Request) { r.SpanID = "bad" }}, {"send is activity", "spiffe://test/sender", func(r *shadi.Request) { r.SpanID = r.SendSpanID }}, {"mixed trace", "spiffe://test/sender", func(r *shadi.Request) { r.SendTraceID = strings.Repeat("a", 32) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := testRequest()
			tc.change(&event)
			w := serve(h, "/evaluate", event, tc.identity)
			if w.Code < 400 {
				t.Fatalf("accepted: %s", w.Body)
			}
		})
	}
	if w := serve(h, "/evaluate", map[string]any{"prompt": "secret"}, "spiffe://test/sender"); w.Code != 400 {
		t.Fatalf("unknown field: %d", w.Code)
	}
	if w := serve(h, "/evaluate", strings.Repeat("x", 5000), "spiffe://test/sender"); w.Code != 413 {
		t.Fatalf("body limit: %d", w.Code)
	}
	h, _ = newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
		t.Error("CF called for saturated admission")
		return req.ActionAllow, nil
	}, shadi.Dependencies{Requests: admission.New(0)})
	if w := serve(h, "/evaluate", testRequest(), "spiffe://test/sender"); w.Code != 503 {
		t.Fatalf("saturation: %d", w.Code)
	}
}

type toggledGate struct{ inactive bool }

func (g *toggledGate) Check() error {
	if g.inactive {
		return runtimegate.ErrInactive
	}
	return nil
}

func (g *toggledGate) Checkpoint() (uint64, error) { return 1, g.Check() }

func (g *toggledGate) CheckCheckpoint(uint64) error { return g.Check() }

func (g *toggledGate) Grant() (runtimegate.State, error) {
	if err := g.Check(); err != nil {
		return runtimegate.State{}, err
	}
	return (testActiveGate{}).Grant()
}

func TestActivationFencesBeforeCFAndHeldAllow(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(map[bool]string{true: "before-CF", false: "held-allow"}[before], func(t *testing.T) {
			gate := &toggledGate{inactive: before}
			calls := 0
			h, store := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) {
				calls++
				gate.inactive = true
				return req.ActionAllow, nil
			}, shadi.Dependencies{ActivationGate: gate})
			w := serve(h, "/evaluate", testRequest(), "spiffe://test/sender")
			if w.Code != http.StatusServiceUnavailable || calls != map[bool]int{true: 0, false: 1}[before] {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, calls, w.Body.String())
			}
			if !before && (len(store.values) != 1 || store.values[0].AppliedOutcome == req.OutcomeAllowed) {
				t.Fatalf("stale allow record: %+v", store.values)
			}
		})
	}
}

func TestPhysicalReplicasShareOnlyExactLogicalIdentityAndRetireCertificates(t *testing.T) {
	c := testConfig()
	first := c.Hosts[0]
	replacement := first
	replacement.CertificateURI += "/pod/replacement"
	c.Hosts = append(c.Hosts, replacement)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	invalid := c
	invalid.Hosts = append([]shadi.Host(nil), c.Hosts...)
	invalid.Hosts[2].AgentID = "different-canonical-agent"
	if err := invalid.Validate(); err == nil {
		t.Fatal("physical replica changed logical identity")
	}
	client := cfFunc(func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	h, _ := newConfiguredHandler(t, c, client, 100*time.Millisecond)
	if w := serve(h, "/evaluate", testRequest(), replacement.CertificateURI); w.Code != http.StatusOK {
		t.Fatalf("qualified replacement denied: %s", w.Body.String())
	}
	c.Hosts = []shadi.Host{c.Hosts[1], replacement}
	h, _ = newConfiguredHandler(t, c, client, 100*time.Millisecond)
	if w := serve(h, "/evaluate", testRequest(), first.CertificateURI); w.Code != http.StatusForbidden {
		t.Fatal("retired physical credential remained trusted")
	}
}

// The original deadline includes delivery of a classified timeout receipt.
func TestActivityDeadlineLeavesTimeForTimeoutReceipt(t *testing.T) {
	carrier := time.Now().Add(500 * time.Millisecond)
	h, store := newConfiguredHandler(t, testConfig(), func(ctx context.Context, _ cf.Request) (req.Action, error) {
		deadline, _ := ctx.Deadline()
		if carrier.Sub(deadline) < 40*time.Millisecond {
			t.Fatal("CF consumed the response budget")
		}
		<-ctx.Done()
		return req.ActionUnspecified, ctx.Err()
	}, time.Second)
	event := testRequest()
	event.ApplicationEvidence = true
	event.DecisionDeadlineMS = json.RawMessage([]byte(fmt.Sprint(carrier.UnixMilli())))
	response := serve(h, "/evaluate", event, "spiffe://test/sender")
	var verdict shadi.Response
	if err := json.Unmarshal(response.Body.Bytes(), &verdict); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusServiceUnavailable || verdict.Decision != "deny" || verdict.AuthorizationRecordID == "" || verdict.DegradationReason == "" {
		t.Fatalf("missing timeout receipt: %d %s", response.Code, response.Body)
	}
	if !time.Now().Before(carrier) {
		t.Fatal("receipt arrived after host deadline")
	}
	if len(store.values) != 1 || store.values[0].ID != verdict.AuthorizationRecordID {
		t.Fatal("missing authorization")
	}
}

func TestActivityDecisionDeadlineRejectsExpiredBeforeCFAndClampsFuture(t *testing.T) {
	for _, offset := range []time.Duration{-time.Second, 30 * time.Millisecond, time.Hour} {
		calls := 0
		h, _ := newTestHandler(t, func(ctx context.Context, _ cf.Request) (req.Action, error) {
			calls++
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 100*time.Millisecond {
				t.Error("missing bounded deadline")
			}
			if offset == 30*time.Millisecond && time.Until(deadline) > 30*time.Millisecond {
				t.Error("publication budget reset")
			}
			return req.ActionAllow, nil
		})
		event := testRequest()
		data, _ := json.Marshal(event)
		var payload map[string]any
		_ = json.Unmarshal(data, &payload)
		payload["decision_deadline_ms"] = time.Now().Add(offset).UnixMilli()
		w := serve(h, "/evaluate", payload, "spiffe://test/sender")
		if offset < 0 {
			if calls != 0 || w.Code < 400 {
				t.Fatalf("expired decision called CF: %d %d", calls, w.Code)
			}
		} else if calls != 1 || w.Code != 200 {
			t.Fatalf("valid deadline rejected: %d %d %s", calls, w.Code, w.Body)
		}
	}
}
