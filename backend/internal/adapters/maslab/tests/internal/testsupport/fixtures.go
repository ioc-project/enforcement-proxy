// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package testsupport

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/google/uuid"
	"google.golang.org/grpc"
)

type RPCFunc func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error)

type rpcFixture struct {
	api.EnforcementClient
	evaluate RPCFunc
}

func (f rpcFixture) GetDisposition(ctx context.Context, in *api.GetDispositionRequest, _ ...grpc.CallOption) (*api.GetDispositionResponse, error) {
	return f.evaluate(ctx, in)
}

func Client(f RPCFunc) cf.Client { return cf.NewForClient(rpcFixture{evaluate: f}, time.Second) }

type Records struct {
	sync.Mutex
	Values []req.Record
}

func (s *Records) Create(_ context.Context, r req.Record) error {
	s.Lock()
	defer s.Unlock()
	s.Values = append(s.Values, r)
	return nil
}

func Config() maslab.Config {
	return maslab.Config{
		MASID: "mas",
		Identities: []maslab.Identity{
			{Name: "sender", ID: "agent-1", CertificateURI: "spiffe://test/sender"},
			{Name: "peer", ID: "agent-2"},
		},
		Routes: []maslab.Route{
			{Source: "sender", Destination: "peer", Kind: "delegation", Transport: "http"},
			{Source: "sender", Destination: "peer", Kind: "release", Transport: "http"},
			{Source: "sender", Destination: "peer", Kind: "tool", Transport: "http", Tool: "write"},
		},
	}
}

func Request() maslab.Request {
	return maslab.Request{
		EvaluationID: uuid.NewString(), Destination: "peer", Kind: "delegation", Transport: "http", SessionID: "conversation-1",
		TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef",
		SendTraceID: "fedcba9876543210fedcba9876543210", SendSpanID: "fedcba9876543210",
		DeadlineMS: time.Now().Add(5 * time.Second).UnixMilli(),
	}
}

func Handler(t *testing.T, f RPCFunc, timeout time.Duration, dependencies ...maslab.Dependencies) (*maslab.Handler, *Records) {
	t.Helper()
	store := new(Records)
	h, err := maslab.NewHandler(Config(), mediation.Service{CF: Client(f), Store: store}, timeout, dependencies...)
	if err != nil {
		t.Fatal(err)
	}
	return h, store
}

func Serve(h http.Handler, in any, identity string) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(in)
	return ServeRaw(context.Background(), h, http.MethodPost, "/evaluate", raw, identity)
}

func ServeRaw(ctx context.Context, h http.Handler, method, path string, raw []byte, identity string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewReader(raw)).WithContext(ctx)
	if identity != "" {
		uri, _ := url.Parse(identity)
		cert := &x509.Certificate{URIs: []*url.URL{uri}}
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
