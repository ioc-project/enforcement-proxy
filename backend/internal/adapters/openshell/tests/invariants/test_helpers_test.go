// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package invariants_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/metadata"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/admission"
	openshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/correlation"
	responsemetrics "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/diagnostics"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type cfFunc func(context.Context, cf.Request) (req.Action, error)

func (f cfFunc) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }

func (cfFunc) Close() error { return nil }

type recordStore struct {
	sync.Mutex
	values []req.Record
}

func (s *recordStore) Create(_ context.Context, r req.Record) error {
	s.Lock()
	defer s.Unlock()
	s.values = append(s.values, r)
	return nil
}

func (s *recordStore) all() []req.Record {
	s.Lock()
	defer s.Unlock()
	return append([]req.Record(nil), s.values...)
}

type activeGate struct {
	revoked             atomic.Bool
	config              openshell.Config
	requests, responses *admission.Semaphore
	correlations        *correlation.Tracker
	diagnostics         *responsemetrics.Counter
}

func (g *activeGate) Check() error {
	if g.revoked.Load() {
		return runtimegate.ErrInactive
	}
	return nil
}

func (g *activeGate) Checkpoint() (uint64, error) { return 1, g.Check() }

func (g *activeGate) CheckCheckpoint(uint64) error { return g.Check() }

func (g *activeGate) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, g.Check()
}

func fixture(t *testing.T, fn cfFunc) (*openshell.Handler, *recordStore, ed25519.PrivateKey, *activeGate) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	config := openshell.Config{GatewayID: "gateway", Audience: "audience", PublicKeyFile: "/public.pem", Activation: &runtimegate.Reference{Path: "/control", Epoch: "epoch", Generation: "generation"}, Sandboxes: []openshell.Sandbox{{ID: "sandbox", MASID: "canonical-mas", AgentID: "canonical-source", Routes: []openshell.Route{{Scheme: "https", Host: "model.example", Port: 443, Method: "POST", Path: "/v1/chat/completions", DestinationAgentID: "canonical-llm", Protocol: "llm", ItemKind: "l9_message", ActivityContext: "http"}}}}}
	if err := config.Validate(); err != nil {
		t.Fatal(err)
	}
	store := new(recordStore)
	counter := new(responsemetrics.Counter)
	gate := &activeGate{config: config, requests: admission.New(32), responses: admission.New(32), correlations: correlation.New(counter), diagnostics: counter}
	h, err := openshell.NewHandler(config, mediation.Service{CF: fn, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 64, Redactors: []*regexp.Regexp{regexp.MustCompile("secret")}}}, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 4096, 40*time.Millisecond, openshell.Dependencies{ActivationGate: gate, Requests: gate.requests, Responses: gate.responses, Correlations: gate.correlations, Diagnostics: gate.diagnostics})
	if err != nil {
		t.Fatal(err)
	}
	return h, store, key, gate
}

func token(key ed25519.PrivateKey, changes map[string]any) string {
	header, _ := json.Marshal(map[string]any{"alg": "EdDSA", "typ": "openshell-ext+jwt", "kid": "operator-key-id"})
	claims := map[string]any{"iss": "openshell-gateway:gateway", "aud": "audience", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(), "jti": "reusable-token-id", "sub": "spiffe://openshell/sandbox/sandbox", "caller_kind": "supervisor", "sandbox_id": "sandbox"}
	for k, v := range changes {
		claims[k] = v
	}
	raw, _ := json.Marshal(claims)
	message := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(raw)
	return message + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(message)))
}

func authContext(key ed25519.PrivateKey) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token(key, nil)))
}

func request(id string) *pb.HttpRequestEvaluation {
	return &pb.HttpRequestEvaluation{Phase: pb.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_PRE_CREDENTIALS, Context: &pb.RequestContext{SandboxId: "sandbox", RequestId: id, Sandbox: "untrusted-display-name"}, Target: &pb.HttpRequestTarget{Scheme: "https", Host: "model.example", Port: 443, Method: "POST", Path: "/v1/chat/completions"}, Headers: []*pb.HttpHeader{{Name: "traceparent", Value: "00-0123456789abcdef0123456789abcdef-1111111111111111-01"}, {Name: "content-type", Value: "application/json"}, {Name: "x-source-agent-id", Value: "forged"}}, Body: []byte(`{"message":"secret"}`)}
}
