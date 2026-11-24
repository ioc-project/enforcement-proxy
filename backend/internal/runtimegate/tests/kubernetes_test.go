// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	runtimegate "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestKubernetesGateRequiresFreshBoundPodAndRevokes(t *testing.T) {
	expires := time.Now().Add(20 * time.Second)
	var revoked atomic.Bool
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		w := &testResponse{header: make(http.Header)}
		if r.URL.Path != "/apis/ioc.cisco.com/v1alpha1/namespaces/team/mediationbindings/one" || r.Header.Get("Authorization") != "Bearer protected" {
			t.Error("incorrect scoped request")
		}
		json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"uid": "binding"}, "status": map[string]any{"runtimeGate": runtimegate.KubernetesGrant{State: runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, Revoked: revoked.Load(), ExpiresAt: expires}, Pods: map[string][]string{"pod": {"10.0.0.2"}}}}})

		return w.response(), nil
	})}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "uid"), []byte("pod"), 0600)
	os.WriteFile(filepath.Join(dir, "token"), []byte("protected"), 0600)
	cfg := runtimegate.KubernetesConfig{Namespace: "team", Binding: "one", BindingUID: "binding", Epoch: "epoch", Generation: "generation", PodUIDPath: filepath.Join(dir, "uid"), TokenPath: filepath.Join(dir, "token"), Server: "https://kubernetes.invalid"}
	gate, err := runtimegate.NewKubernetesWithClient(cfg, client, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if err := gate.Check(); err == nil {
		t.Fatal("unobserved grant admitted")
	}
	if err := gate.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := gate.Check(); err != nil {
		t.Fatal(err)
	}
	revoked.Store(true)
	_ = gate.Refresh(context.Background())
	if err := gate.Check(); err == nil {
		t.Fatal("revoked grant admitted")
	}
}

func TestKubernetesGateRejectsOtherPodAndFailedObservation(t *testing.T) {
	var failed atomic.Bool
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		w := &testResponse{header: make(http.Header)}
		if failed.Load() {
			w.WriteHeader(503)
			return w.response(), nil
		}
		json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"uid": "binding"}, "status": map[string]any{"runtimeGate": runtimegate.KubernetesGrant{State: runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(time.Hour)}, Pods: map[string][]string{"other": {"10.0.0.2"}}}}})

		return w.response(), nil
	})}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "uid"), []byte("pod"), 0600)
	os.WriteFile(filepath.Join(dir, "token"), []byte("token"), 0600)
	gate, err := runtimegate.NewKubernetesWithClient(runtimegate.KubernetesConfig{Namespace: "team", Binding: "one", BindingUID: "binding", Epoch: "epoch", Generation: "generation", PodUIDPath: filepath.Join(dir, "uid"), TokenPath: filepath.Join(dir, "token"), Server: "https://kubernetes.invalid"}, client, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if err := gate.Refresh(context.Background()); err == nil {
		t.Fatal("other Pod grant accepted")
	}
	if err := gate.Check(); err == nil {
		t.Fatal("replacement pod inherited grant")
	}
	failed.Store(true)
	if err := gate.Refresh(context.Background()); err == nil {
		t.Fatal("API failure accepted")
	}
	if err := gate.Check(); err == nil {
		t.Fatal("API failure retained admission")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func TestKubernetesGateRejectsTerminatingBinding(t *testing.T) {
	expires := time.Now().Add(20 * time.Second)
	var terminating atomic.Bool
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		w := &testResponse{header: make(http.Header)}
		metadata := map[string]any{"uid": "binding", "name": "one", "namespace": "team"}
		if terminating.Load() {
			metadata["deletionTimestamp"] = time.Now().UTC().Format(time.RFC3339)
		}
		json.NewEncoder(w).Encode(map[string]any{"metadata": metadata, "status": map[string]any{"runtimeGate": runtimegate.KubernetesGrant{State: runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: expires}, Pods: map[string][]string{"pod": {"10.0.0.2"}}}}})
		return w.response(), nil
	})}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "uid"), []byte("pod"), 0600)
	os.WriteFile(filepath.Join(dir, "token"), []byte("protected"), 0600)
	gate, err := runtimegate.NewKubernetesWithClient(runtimegate.KubernetesConfig{Namespace: "team", Binding: "one", BindingUID: "binding", Epoch: "epoch", Generation: "generation", PodUIDPath: filepath.Join(dir, "uid"), TokenPath: filepath.Join(dir, "token"), Server: "https://kubernetes.invalid"}, client, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if err := gate.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := gate.Check(); err != nil {
		t.Fatal(err)
	}
	terminating.Store(true)
	if err := gate.Refresh(context.Background()); err == nil {
		t.Fatal("terminating binding retained admission")
	}
	if err := gate.Check(); err == nil {
		t.Fatal("terminating binding grant remained active")
	}
}

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type testResponse struct {
	bytes.Buffer
	header http.Header
	code   int
}

func (w *testResponse) Header() http.Header  { return w.header }
func (w *testResponse) WriteHeader(code int) { w.code = code }
func (w *testResponse) response() *http.Response {
	code := w.code
	if code == 0 {
		code = 200
	}
	return &http.Response{StatusCode: code, Header: w.header, Body: io.NopCloser(bytes.NewReader(w.Bytes()))}
}

func TestKubernetesObservationDiagnosticsAreSafeAndTransitionBounded(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	failed := true
	timedOut := false
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if timedOut {
			return nil, errors.Join(context.DeadlineExceeded, errors.New("private-transport-detail"))
		}
		w := &testResponse{header: make(http.Header)}
		if failed {
			w.WriteHeader(503)
			w.Write([]byte("private-response-body"))
		} else {
			json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"uid": "binding"}, "status": map[string]any{"runtimeGate": runtimegate.KubernetesGrant{State: runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, Pods: map[string][]string{"pod": {"10.0.0.2"}}}}})
		}
		return w.response(), nil
	})}
	dir := t.TempDir()
	uid := filepath.Join(dir, "private-uid")
	token := filepath.Join(dir, "private-token")
	os.WriteFile(uid, []byte("pod"), 0600)
	os.WriteFile(token, []byte("private-token-value"), 0600)
	gate, err := runtimegate.NewKubernetesWithClient(runtimegate.KubernetesConfig{Namespace: "team", Binding: "one", BindingUID: "binding", Epoch: "epoch", Generation: "generation", PodUIDPath: uid, TokenPath: token, Server: "https://kubernetes.invalid"}, client, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	for i := 0; i < 4; i++ {
		if gate.Refresh(context.Background()) != runtimegate.ErrInactive {
			t.Fatal("API failure changed fail-closed error")
		}
	}
	failed = false
	if err := gate.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	failed = true
	if gate.Refresh(context.Background()) != runtimegate.ErrInactive {
		t.Fatal("failed refresh admitted")
	}
	timedOut = true
	for i := 0; i < 3; i++ {
		if gate.Refresh(context.Background()) != runtimegate.ErrInactive {
			t.Fatal("API timeout changed fail-closed error")
		}
	}
	text := output.String()
	for _, secret := range []string{uid, token, "private-token-value", "private-response-body", "private-transport-detail"} {
		if strings.Contains(text, secret) {
			t.Fatal("private observation data leaked")
		}
	}
	count := 0
	causes := map[string]int{}
	decoder := json.NewDecoder(strings.NewReader(text))
	for decoder.More() {
		var event map[string]any
		if decoder.Decode(&event) != nil {
			t.Fatal("invalid log")
		}
		if event["stage"] == "runtime_activation.observation_rejected" {
			count++
			causes[event["cause"].(string)]++
			if (event["cause"] != "api_status" && event["cause"] != "api_timeout") || event["binding"] != "one" || event["namespace"] != "team" {
				t.Fatalf("missing safe diagnostics: %v", event)
			}
		}
	}
	if count != 3 || causes["api_status"] != 2 || causes["api_timeout"] != 1 {
		t.Fatalf("same failure logged each refresh or recovery lost: %d", count)
	}
}
