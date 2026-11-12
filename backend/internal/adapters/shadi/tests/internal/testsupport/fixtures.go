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
	"os"
	"path/filepath"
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

type ActiveGate struct{}

func (ActiveGate) Check() error { return nil }

func (ActiveGate) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "test-epoch", Generation: "test-generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, nil
}

type CFFunc func(context.Context, cf.Request) (req.Action, error)

func (f CFFunc) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }

func (CFFunc) Close() error { return nil }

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

func Config() shadi.Config {
	return shadi.Config{Hosts: []shadi.Host{
		{CertificateURI: "spiffe://test/sender", MASID: "mas", AgentID: "agent-a", LocalAgent: "sender", DID: "did:key:sender", SLIMName: "test/mas/sender"},
		{CertificateURI: "spiffe://test/receiver", MASID: "mas", AgentID: "agent-b", LocalAgent: "receiver", DID: "did:key:receiver", SLIMName: "test/mas/receiver"},
	}, Routes: []shadi.Route{{Source: "sender", Destination: "receiver"}}}
}

func Request() shadi.Request {
	return shadi.Request{EvaluationID: uuid.NewString(), MessageID: "reusable-message-id", LocalAgent: "sender", DestinationDID: "did:key:receiver", Point: "sender", TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef", SendTraceID: "0123456789abcdef0123456789abcdef", SendSpanID: "fedcba9876543210"}
}

func NewHandler(t *testing.T, client CFFunc) (*shadi.Handler, *Records) {
	t.Helper()
	store := new(Records)
	config := Config()
	config.Activation = ActivationReference(t)
	h, err := shadi.NewHandler(config, mediation.Service{CF: client, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 1024, Redactors: []*regexp.Regexp{regexp.MustCompile(`secret`)}}}, 4096, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	return h, store
}

func Serve(h *shadi.Handler, path string, body any, identity string) *httptest.ResponseRecorder {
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

func (ActiveGate) Checkpoint() (uint64, error) { return 1, nil }

func (ActiveGate) CheckCheckpoint(token uint64) error {
	if token != 1 {
		return runtimegate.ErrInactive
	}
	return nil
}

func ActivationReference(t *testing.T) *runtimegate.Reference {
	t.Helper()
	path := filepath.Join(t.TempDir(), "activation.json")
	state := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return &runtimegate.Reference{Path: path, Epoch: state.Epoch, Generation: state.Generation}
}
