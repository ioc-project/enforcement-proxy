// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadiverifier

import (
	"context"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"net/http"
	"testing"
)

type toggledGate struct{ inactive bool }

func (g *toggledGate) Check() error {
	if g.inactive {
		return runtimegate.ErrInactive
	}
	return nil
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
			})
			h.gate = gate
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

func TestProductionHandlerRequiresControllerActivation(t *testing.T) {
	h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	if _, err := NewHandler(testConfig(), h.core, 4096, h.timeout); err == nil {
		t.Fatal("production verifier accepted ungated configuration")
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
	invalid.Hosts = append([]Host(nil), c.Hosts...)
	invalid.Hosts[2].AgentID = "different-canonical-agent"
	if err := invalid.Validate(); err == nil {
		t.Fatal("physical replica changed logical identity")
	}
	h, _ := newTestHandler(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	h.config = c
	if w := serve(h, "/evaluate", testRequest(), replacement.CertificateURI); w.Code != http.StatusOK {
		t.Fatalf("qualified replacement denied: %s", w.Body.String())
	}
	c.Hosts = []Host{c.Hosts[1], replacement}
	h.config = c
	if w := serve(h, "/evaluate", testRequest(), first.CertificateURI); w.Code != http.StatusForbidden {
		t.Fatal("retired physical credential remained trusted")
	}
}

func (g *toggledGate) Checkpoint() (uint64, error)  { return 1, g.Check() }
func (g *toggledGate) CheckCheckpoint(uint64) error { return g.Check() }

func (g *toggledGate) Grant() (runtimegate.State, error) {
	if err := g.Check(); err != nil {
		return runtimegate.State{}, err
	}
	return (testActiveGate{}).Grant()
}
