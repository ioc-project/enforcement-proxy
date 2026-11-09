// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCheckpointRejectsHeldDecisionAfterObservedRevocationAndResume(t *testing.T) {
	for _, platform := range []string{"file", "kubernetes"} {
		t.Run(platform, func(t *testing.T) {
			gate, state, publish := checkpointFixture(t, platform)
			token, err := Checkpoint(gate)
			if err != nil || token == 0 {
				t.Fatal("active checkpoint unavailable", err)
			}
			state.Revision++
			publish(*state)
			if err := CheckCheckpoint(gate, token); err != nil {
				t.Fatal("ordinary renewal invalidated held decision", err)
			}
			state.Revision++
			state.Revoked = true
			publish(*state)
			if err := gate.Check(); err == nil {
				t.Fatal("revoked grant admitted")
			}
			state.Revision++
			state.Revoked = false
			publish(*state)
			if err := gate.Check(); err != nil {
				t.Fatal("new active grant unavailable", err)
			}
			if err := CheckCheckpoint(gate, token); err == nil {
				t.Fatal("held decision resurrected after revocation")
			}
			fresh, err := Checkpoint(gate)
			if err != nil || CheckCheckpoint(gate, fresh) != nil {
				t.Fatal("fresh decision rejected after reactivation", err)
			}
		})
	}
}

func TestCheckpointRejectsHeldDecisionAfterLeaseExpiryAndResume(t *testing.T) {
	for _, platform := range []string{"file", "kubernetes"} {
		t.Run(platform, func(t *testing.T) {
			gate, state, publish := checkpointFixture(t, platform)
			token, err := Checkpoint(gate)
			if err != nil {
				t.Fatal(err)
			}
			switch g := gate.(type) {
			case *FileGate:
				g.clock.(*testClock).elapsed = DefaultMaxLease
			case *KubernetesGate:
				g.mu.Lock()
				g.deadline = time.Now().Add(-time.Second)
				g.mu.Unlock()
			}
			if err := gate.Check(); err == nil {
				t.Fatal("expired lease admitted")
			}
			state.Revision++
			publish(*state)
			if err := gate.Check(); err != nil {
				t.Fatal(err)
			}
			if err := CheckCheckpoint(gate, token); err == nil {
				t.Fatal("lease renewal resurrected held decision")
			}
		})
	}
}

func TestCheckpointRejectsHeldDecisionAfterReadFailureAndResume(t *testing.T) {
	for _, platform := range []string{"file", "kubernetes"} {
		t.Run(platform, func(t *testing.T) {
			gate, state, publish := checkpointFixture(t, platform)
			token, err := Checkpoint(gate)
			if err != nil {
				t.Fatal(err)
			}
			switch g := gate.(type) {
			case *FileGate:
				if err := os.Remove(g.path); err != nil {
					t.Fatal(err)
				}
			case *KubernetesGate:
				g.cfg.BindingUID = "replacement"
				if err := g.refresh(context.Background()); err == nil {
					t.Fatal("invalid API observation admitted")
				}
				g.cfg.BindingUID = "binding"
			}
			if err := gate.Check(); err == nil {
				t.Fatal("unavailable activation admitted")
			}
			state.Revision++
			publish(*state)
			if err := gate.Check(); err != nil {
				t.Fatal(err)
			}
			if err := CheckCheckpoint(gate, token); err == nil {
				t.Fatal("recovery resurrected pending decision from before failed observation")
			}
		})
	}
}

func checkpointFixture(t *testing.T, platform string) (Checker, *State, func(State)) {
	t.Helper()
	if platform == "file" {
		gate, _, state := gateFixture(t)
		return gate, &state, func(next State) { writeState(t, gate.path, next) }
	}
	state := State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
	directory := t.TempDir()
	uid, token := filepath.Join(directory, "uid"), filepath.Join(directory, "token")
	if err := os.WriteFile(uid, []byte("pod"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("token"), 0600); err != nil {
		t.Fatal(err)
	}
	api := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		response := &testResponse{header: http.Header{}}
		_ = json.NewEncoder(response).Encode(map[string]any{"metadata": map[string]any{"uid": "binding"}, "status": map[string]any{"runtimeGate": KubernetesGrant{State: state, Pods: map[string][]string{"pod": {"10.0.0.1"}}}}})
		return response.response(), nil
	})}
	gate, err := newKubernetes(KubernetesConfig{Namespace: "team", Binding: "one", BindingUID: "binding", Epoch: state.Epoch, Generation: state.Generation, PodUIDPath: uid, TokenPath: token, Server: "https://kubernetes.invalid"}, api, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gate.Close() })
	if err := gate.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return gate, &state, func(next State) {
		state = next
		_ = gate.refresh(context.Background())
	}
}

type checkOnlyGate struct{}

func (checkOnlyGate) Check() error { return nil }

func TestCheckpointRequiresGenerationAwareGate(t *testing.T) {
	for _, gate := range []Checker{nil, checkOnlyGate{}} {
		if _, err := Checkpoint(gate); err == nil {
			t.Fatal("gate without checkpoint contract admitted")
		}
		if err := CheckCheckpoint(gate, 1); err == nil {
			t.Fatal("gate without checkpoint contract released held decision")
		}
	}
}

func TestAdmissionKeepsOriginalLeaseAcrossControllerRenewal(t *testing.T) {
	gate, clock, state := gateFixture(t)
	clock.wall = time.Now()
	state.ExpiresAt = clock.wall.Add(80 * time.Millisecond)
	writeState(t, gate.path, state)
	admission, err := Begin(gate)
	if err != nil {
		t.Fatal(err)
	}
	state.Revision++
	state.ExpiresAt = clock.wall.Add(time.Hour)
	writeState(t, gate.path, state)
	if err := admission.Check(gate); err != nil {
		t.Fatal("ordinary renewal retired unexpired admission", err)
	}
	if admission.Proof.Revision != 1 {
		t.Fatal("renewal replaced the held admission proof")
	}
	time.Sleep(100 * time.Millisecond)
	if err := gate.Check(); err != nil {
		t.Fatal("new grant was not active", err)
	}
	if err := admission.Check(gate); err == nil {
		t.Fatal("renewal extended outstanding authorization beyond its original lease")
	}
}

func TestAdmissionCannotOutliveItsMonotonicBoundOrUseAnUnknownGate(t *testing.T) {
	gate, clock, state := gateFixture(t)
	clock.wall = time.Now()
	state.ExpiresAt = clock.wall.Add(time.Hour)
	writeState(t, gate.path, state)
	admission, err := Begin(gate)
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(admission.deadline) > DefaultMaxLease {
		t.Fatal("unbounded admission lifetime")
	}
	admission.deadline = time.Now().Add(-time.Millisecond)
	if err := admission.Check(gate); err == nil {
		t.Fatal("monotonic expiration admitted held decision")
	}
	for _, checker := range []Checker{nil, checkOnlyGate{}} {
		if _, err := Begin(checker); err == nil {
			t.Fatal("unknown gate created an admission")
		}
	}
}
