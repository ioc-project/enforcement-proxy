// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package authorization_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	ext "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/extensionv1"
	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestJWTAndIdentityBinding(t *testing.T) {
	var calls atomic.Int32
	h, store, key, _ := support.Fixture(t, func(context.Context, cf.Request) (req.Action, error) { calls.Add(1); return req.ActionAllow, nil })
	for _, changes := range []map[string]any{{"iss": "other"}, {"aud": "other"}, {"aud": []string{"audience"}}, {"exp": 1}, {"iat": nil}, {"iat": time.Now().Add(-2 * time.Hour).Unix()}, {"sub": "other"}, {"jti": ""}, {"sandbox_id": "other"}, {"caller_kind": "gateway"}, {"nbf": time.Now().Add(time.Hour).Unix()}} {
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+support.Token(key, changes)))
		if _, err := h.EvaluateHttpRequest(ctx, support.Request("id")); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("accepted forged claims %v: %v", changes, err)
		}
	}
	if _, err := h.EvaluateHttpRequest(context.Background(), support.Request("id")); status.Code(err) != codes.Unauthenticated {
		t.Fatal(err)
	}
	_, wrong, _ := ed25519.GenerateKey(rand.Reader)
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+support.Token(wrong, nil)))
	if _, err := h.EvaluateHttpRequest(ctx, support.Request("id")); status.Code(err) != codes.Unauthenticated {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid caller reached CF")
	}
	if len(store.All()) != 0 {
		t.Fatal("unverified identity produced trusted audit evidence")
	}
}

func TestManifestAndConfig(t *testing.T) {
	h, _, key, _ := support.Fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	manifest, err := h.Describe(support.AuthContext(key), &pb.MiddlewareDescribeRequest{Gateway: &ext.PeerMetadata{ProtocolVersion: &ext.ProtocolVersion{Major: 1}}})
	if err != nil || len(manifest.Bindings) != 2 || manifest.ExpectedAudience != "audience" {
		t.Fatal(manifest, err)
	}
	config, _ := structpb.NewStruct(map[string]any{"allow": true})
	result, err := h.ValidateConfig(support.AuthContext(key), &pb.ValidateConfigRequest{Config: config})
	if err != nil || result.Valid {
		t.Fatal("workload selected a verdict")
	}
}

func TestReferenceOnlyAndHonestAuthorization(t *testing.T) {
	var calls int
	h, store, key, _ := support.Fixture(t, func(_ context.Context, r cf.Request) (req.Action, error) {
		calls++
		if r.MASID != "canonical-mas" || r.SourceAgentID != "canonical-source" || r.DestinationAgentID != "canonical-llm" || r.SpanID != "1111111111111111" || r.Extra[cf.KeyAdapter] != cf.AdapterOpenShellMiddleware || r.Extra[cf.KeyTransport] != cf.TransportHTTP {
			t.Errorf("wrong bound reference: %+v", r)
		}
		for _, v := range r.Extra {
			if strings.Contains(v, "secret") {
				t.Error("plaintext in CF extra")
			}
		}
		return req.ActionAllow, nil
	})
	for _, id := range []string{"request-1", "request-2"} {
		result, err := h.EvaluateHttpRequest(support.AuthContext(key), support.Request(id))
		if err != nil || result.Decision != pb.Decision_DECISION_ALLOW || result.HasBody || len(result.HeaderMutations) != 0 {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
	rows := store.All()
	if calls != 2 || len(rows) != 2 || rows[0].MiddlewareAuthorization.Context.EvaluationID == rows[1].MiddlewareAuthorization.Context.EvaluationID {
		t.Fatal("authorization reused")
	}
	for _, r := range rows {
		if r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified || !r.SubmittedForm.Redacted {
			t.Fatalf("dishonest capture %+v", r)
		}
		if _, err := auditcodec.Validate(r); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConcurrentCorrelation(t *testing.T) {
	h, store, key, _ := support.Fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, err := h.EvaluateHttpRequest(support.AuthContext(key), support.Request(fmt.Sprint(i)))
			if err != nil || out.Decision != pb.Decision_DECISION_ALLOW {
				t.Error(out, err)
			}
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, r := range store.All() {
		id := r.MiddlewareAuthorization.Context.EvaluationID
		if seen[id] {
			t.Fatal("crossed evaluations")
		}
		seen[id] = true
	}
	if len(seen) != 8 {
		t.Fatal(len(seen))
	}
}
