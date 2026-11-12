// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate_test

import (
	"bytes"
	"context"
	"encoding/json"
	runtimegate "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
