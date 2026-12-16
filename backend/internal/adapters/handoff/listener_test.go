// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package handoff

import (
	"context"
	"crypto/x509"
	"errors"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type handoffTest struct {
	action  req.Action
	err     error
	calls   []cf.Request
	records []req.Record
	revoke  bool
}

func (f *handoffTest) Check() error {
	if f.revoke && len(f.calls) > 0 {
		return errors.New("revoked")
	}
	return nil
}
func (f *handoffTest) Close() error { return nil }
func (f *handoffTest) GetDisposition(_ context.Context, r cf.Request) (req.Action, error) {
	f.calls = append(f.calls, r)
	return f.action, f.err
}
func (f *handoffTest) Create(_ context.Context, r req.Record) error {
	f.records = append(f.records, r)
	return nil
}

func (f *handoffTest) handler() *handoffs {
	return &handoffs{service: mediation.Service{CF: f, Store: f}, mas: "mas",
		agents: map[string]string{"a": "one", "b": "two"}, callers: map[string]string{"urn:a": "one", "urn:b": "two"},
		pending: map[string]pendingCall{}, active: f, slots: make(chan struct{}, 1)}
}

const parent = "00-11111111111111111111111111111111-2222222222222222-01"

func send(h *handoffs, key, path, span string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://test"+path, nil)
	uri, _ := url.Parse("urn:" + key)
	r.TLS.VerifiedChains = [][]*x509.Certificate{{{URIs: []*url.URL{uri}}}}
	r.Header.Set("traceparent", span)
	r.Header.Set("Ioc-Outcome", "completed")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestInternalCallerAndReceipt(t *testing.T) {
	f := &handoffTest{action: req.ActionAllow}
	h := f.handler()
	for _, test := range [][3]string{{"x", "b", parent}, {"a", "unknown", parent}, {"a", "a", parent}, {"a", "b", "bad"}} {
		if send(h, test[0], "/authorize/"+test[1], test[2]).Code < 400 {
			t.Fatal("invalid handoff admitted")
		}
	}
	if len(f.calls) != 0 {
		t.Fatal("invalid input reached CF")
	}
	r := send(h, "a", "/authorize/b", parent)
	id := r.Header().Get("Ioc-Receipt")
	if r.Code != 204 || id == "" || len(f.records) != 0 {
		t.Fatal("invalid pending authorization")
	}
	if send(h, "a", "/authorize/b", parent).Code != 503 {
		t.Fatal("capacity bypass")
	}
	if send(h, "b", "/finish/"+id, parent).Code != 404 {
		t.Fatal("other client redeemed receipt")
	}
	if send(h, "a", "/finish/"+id, parent).Code != 204 || send(h, "a", "/finish/"+id, parent).Code != 404 {
		t.Fatal("receipt reuse")
	}
	if len(f.calls) != 1 || len(f.records) != 1 || f.records[0].UpstreamInvocation != req.UpstreamCompleted ||
		f.calls[0].SourceAgentID != "one" || f.calls[0].DestinationAgentID != "two" {
		t.Fatal("wrong decision count or attribution")
	}
}

func TestInternalFailClosed(t *testing.T) {
	for _, test := range []struct {
		f      handoffTest
		status int
	}{
		{handoffTest{action: req.ActionBlock}, 403},
		{handoffTest{action: req.ActionAllow, revoke: true}, 503},
		{handoffTest{err: errors.New("offline")}, 503},
		{handoffTest{action: req.ActionModify}, 503},
	} {
		f := &test.f
		r := send(f.handler(), "a", "/authorize/b", parent)
		if r.Code != test.status || r.Header().Get("Ioc-Receipt") != "" || len(f.records) != 1 || f.records[0].UpstreamInvocation != req.UpstreamNotCalled {
			t.Fatal("failed closed evidence incorrect")
		}
	}
}
