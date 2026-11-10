// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package invariants_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	shadi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type testActiveGate struct{}

func (testActiveGate) Check() error { return nil }

func (testActiveGate) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "test-epoch", Generation: "test-generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, nil
}

type cfFunc func(context.Context, cf.Request) (req.Action, error)

func (f cfFunc) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }

func (cfFunc) Close() error { return nil }

type records struct {
	sync.Mutex
	values []req.Record
}

func (s *records) Create(_ context.Context, r req.Record) error {
	s.Lock()
	defer s.Unlock()
	s.values = append(s.values, r)
	return nil
}

func testConfig() shadi.Config {
	return shadi.Config{Hosts: []shadi.Host{
		{CertificateURI: "spiffe://test/sender", MASID: "mas", AgentID: "agent-a", LocalAgent: "sender", DID: "did:key:sender", SLIMName: "test/mas/sender"},
		{CertificateURI: "spiffe://test/receiver", MASID: "mas", AgentID: "agent-b", LocalAgent: "receiver", DID: "did:key:receiver", SLIMName: "test/mas/receiver"},
	}, Routes: []shadi.Route{{Source: "sender", Destination: "receiver"}}}
}

func testRequest() shadi.Request {
	return shadi.Request{EvaluationID: uuid.NewString(), MessageID: "reusable-message-id", LocalAgent: "sender", DestinationDID: "did:key:receiver", Point: "sender", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", SendTraceID: "0123456789abcdef0123456789abcdef", SendSpanID: "fedcba9876543210"}
}

func newTestHandler(t *testing.T, client cfFunc, dependencies ...shadi.Dependencies) (*shadi.Handler, *records) {
	return newConfiguredHandler(t, testConfig(), client, 100*time.Millisecond, dependencies...)
}

func newConfiguredHandler(t *testing.T, config shadi.Config, client cfFunc, timeout time.Duration, dependencies ...shadi.Dependencies) (*shadi.Handler, *records) {
	t.Helper()
	store := new(records)
	dep := shadi.Dependencies{ActivationGate: testActiveGate{}}
	if len(dependencies) > 0 {
		dep = dependencies[0]
		if dep.ActivationGate == nil {
			dep.ActivationGate = testActiveGate{}
		}
	}
	h, err := shadi.NewHandler(config, mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024, Redactors: []*regexp.Regexp{regexp.MustCompile(`secret`)}}}, 4096, timeout, dep)
	if err != nil {
		t.Fatal(err)
	}
	return h, store
}

func serve(h *shadi.Handler, path string, body any, identity string) *httptest.ResponseRecorder {
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
	if identity != "" {
		uri, _ := url.Parse(identity)
		cert := &x509.Certificate{URIs: []*url.URL{uri}}
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func (testActiveGate) Checkpoint() (uint64, error) { return 1, nil }

func (testActiveGate) CheckCheckpoint(token uint64) error {
	if token != 1 {
		return runtimegate.ErrInactive
	}
	return nil
}
