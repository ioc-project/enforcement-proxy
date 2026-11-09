// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestPluginActivationIsRequiredCompleteAndAbsolute(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		valid       bool
	}{
		{"missing activation", "", false},
		{"complete", `,"activation_file":"/control/state.json","activation_epoch":"epoch","activation_generation":"generation"`, true},
		{"relative file", `,"activation_file":"state.json","activation_epoch":"epoch","activation_generation":"generation"`, false},
		{"file only", `,"activation_file":"/control/state.json"`, false},
		{"epoch only", `,"activation_epoch":"epoch"`, false},
		{"generation only", `,"activation_generation":"generation"`, false},
		{"missing generation", `,"activation_file":"/control/state.json","activation_epoch":"epoch"`, false},
		{"missing epoch", `,"activation_file":"/control/state.json","activation_generation":"generation"`, false},
		{"missing file", `,"activation_epoch":"epoch","activation_generation":"generation"`, false},
		{"empty", `,"activation_file":"","activation_epoch":"","activation_generation":""`, false},
		{"null", `,"activation_file":null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParsePluginReference([]byte(`{"spec_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","spec_path":"/spec.yaml","direction":"outbound"` + tc.extra + `}`))
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
			if tc.name == "complete" && (cfg.ActivationFile != "/control/state.json" || cfg.ActivationEpoch != "epoch" || cfg.ActivationGeneration != "generation") {
				t.Fatal("activation config lost")
			}
		})
	}
}

func writeActivation(t *testing.T, path string, s runtimegate.State) {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".next", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".next", path); err != nil {
		t.Fatal(err)
	}
}

func TestActivationFailureIsLocalUnderEitherCFFailurePosture(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		for _, state := range []string{"valid", "expired", "revoked", "generation", "missing", "malformed"} {
			t.Run(string(posture)+"/"+state, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "activation.json")
				s := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
				switch state {
				case "expired":
					s.ExpiresAt = time.Now().Add(-time.Second)
				case "revoked":
					s.Revoked = true
				case "generation":
					s.Generation = "replacement"
				}
				if state != "missing" {
					writeActivation(t, path, s)
				}
				if state == "malformed" {
					if err := os.WriteFile(path, []byte("invalid control"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				gate, err := runtimegate.NewFile(path, "epoch", "generation")
				if err != nil {
					t.Fatal(err)
				}
				client := captureCF{requests: make(chan cf.Request, 1)}
				cb := callbacks{result: make(chan int, 1)}
				f := NewHTTPFilter(Config{Routes: routeConfig(), ActivationGate: gate, Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: posture}}, cb)
				defer f.OnDestroy()
				f.DecodeHeaders(headers{":path": "/v1/chat"}, true)
				code := awaitActivationReply(t, cb.result)
				if state == "valid" {
					if code != 0 || len(client.requests) != 1 {
						t.Fatalf("valid activation rejected: status=%d CF=%d", code, len(client.requests))
					}
				} else if code != 403 || len(client.requests) != 0 {
					t.Fatalf("inactive request reached CF or upstream: status=%d CF=%d", code, len(client.requests))
				}
			})
		}
	}
}

func TestHeldAllowCannotForwardAfterActivationRevocation(t *testing.T) {
	for _, change := range []string{"revoked", "generation", "missing", "expired", "reactivated"} {
		t.Run(change, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "activation.json")
			s := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
			writeActivation(t, path, s)
			gate, err := runtimegate.NewFile(path, "epoch", "generation")
			if err != nil {
				t.Fatal(err)
			}
			started, release := make(chan cf.Request, 1), make(chan struct{})
			client := finalCF(func(ctx context.Context, r cf.Request) (req.Action, error) {
				started <- r
				select {
				case <-release:
					return req.ActionAllow, nil
				case <-ctx.Done():
					return req.ActionUnspecified, ctx.Err()
				}
			})
			audit := &store{}
			cb := callbacks{result: make(chan int, 1)}
			f := NewHTTPFilter(Config{Routes: routeConfig(), ActivationGate: gate, Mediation: mediation.Service{CF: client, Store: audit, FailurePosture: mediation.FailOpen}}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(headers{":path": "/v1/chat"}, true)
			var submitted cf.Request
			select {
			case submitted = <-started:
			case <-time.After(time.Second):
				t.Fatal("CF did not start")
			}
			s.Revision++
			switch change {
			case "revoked", "reactivated":
				s.Revoked = true
			case "generation":
				s.Generation = "new-identity-generation"
			case "expired":
				s.ExpiresAt = time.Now().Add(-time.Second)
			}
			if change == "missing" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				writeActivation(t, path, s)
			}
			if change == "reactivated" {
				if gate.Check() == nil {
					t.Fatal("revocation did not suspend gate")
				}
				s.Revision++
				s.Revoked = false
				writeActivation(t, path, s)
				if err := gate.Check(); err != nil {
					t.Fatalf("new requests cannot resume: %v", err)
				}
			}
			close(release)
			if code := awaitActivationReply(t, cb.result); code != 403 {
				t.Fatalf("held allow reached upstream: status=%d", code)
			}
			f.OnStreamComplete()
			audit.mu.Lock()
			defer audit.mu.Unlock()
			if len(audit.records) != 1 {
				t.Fatalf("final records=%d", len(audit.records))
			}
			r := audit.records[0]
			if r.MASID != submitted.MASID || r.SourceAgentID != submitted.SourceAgentID || r.DestinationAgentID != submitted.DestinationAgentID || r.AppliedOutcome != req.OutcomeDegraded || r.UpstreamInvocation != req.UpstreamNotCalled {
				t.Fatalf("wrong final identity or upstream result: %+v", r)
			}
		})
	}
}

func awaitActivationReply(t *testing.T, replies <-chan int) int {
	t.Helper()
	select {
	case code := <-replies:
		return code
	case <-time.After(time.Second):
		t.Fatal("no filter response")
		return 0
	}
}

func TestBoundRouteTableRejectsProjectionFromDifferentGeneration(t *testing.T) {
	raw := []byte(`{"mediation":{"inbound":{"routes":[]},"outbound":{"routes":[]}}}`)
	path := filepath.Join(t.TempDir(), "profile.yaml")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if _, err := ReadBoundRouteTable(path, "outbound", digest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBoundRouteTable(path, "outbound", digest); err == nil {
		t.Fatal("different projected bytes loaded under current generation")
	}
}

func TestMissingActivationCannotReachCFUnderEitherFailurePosture(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		t.Run(string(posture), func(t *testing.T) {
			client := captureCF{requests: make(chan cf.Request, 1)}
			cb := callbacks{result: make(chan int, 1)}
			filter := NewHTTPFilter(Config{Routes: routeConfig(), Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: posture}}, cb)
			defer filter.OnDestroy()
			filter.DecodeHeaders(headers{":path": "/v1/chat"}, true)
			if code := awaitActivationReply(t, cb.result); code != 403 || len(client.requests) != 0 {
				t.Fatalf("missing activation reached CF or upstream: status=%d CF=%d", code, len(client.requests))
			}
		})
	}
}
