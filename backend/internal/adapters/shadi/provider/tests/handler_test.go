// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package provider_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider"
	config "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

const route = "/providers/openai_base_url/chat/completions"
const parent = "00-11111111111111111111111111111111-2222222222222222-01"

type cfFunc func(context.Context, cf.Request) (req.Action, error)

func (f cfFunc) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }
func (cfFunc) Close() error                                                         { return nil }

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
func state(t *testing.T, path string, revision uint64, revoked bool) {
	t.Helper()
	raw, _ := json.Marshal(runtimegate.State{Epoch: "test", Generation: "generation", Revision: revision, Revoked: revoked, ExpiresAt: time.Now().Add(20 * time.Second)})
	if err := os.WriteFile(path+".next", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".next", path); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T, url string, cfClient cfFunc) (*provider.Handler, *records, string) {
	t.Helper()
	return fixtureWithPublisher(t, url, cfClient, publisherFunc(func(_ context.Context, s activity.Snapshot, p string) (activity.Reference, error) {
		return activity.Reference{TraceID: strings.Repeat("1", 32), SpanID: strings.Repeat("3", 16)}, nil
	}))
}
func fixtureWithPublisher(t *testing.T, url string, cfClient cfFunc, publisher activity.Publisher) (*provider.Handler, *records, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "control.json")
	state(t, path, 1, false)
	gate, err := runtimegate.NewFile(path, "test", "generation")
	if err != nil {
		t.Fatal(err)
	}
	store := new(records)
	c := config.Config{MASID: "mas", Source: "source", Activation: &runtimegate.Reference{Path: path, Epoch: "test", Generation: "generation"}, Routes: []config.Route{{Path: route, URL: url, Destination: "provider-id"}}}
	h, err := provider.New(c, mediation.Service{CF: cfClient, Store: store, FailurePosture: mediation.FailClosed}, gate, nil, 1024, publisher)
	if err != nil {
		t.Fatal(err)
	}
	return h, store, path
}
func request() *http.Request {
	r := httptest.NewRequest("POST", route, strings.NewReader(`{"model":"synthetic","messages":[]}`))
	r.Host = "provider.local"
	r.Header.Set("Traceparent", parent)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Connection", "keep-alive")
	return r
}

func TestProviderRequiresCFBeforeEveryEffect(t *testing.T) {
	var effects, decisions atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if decisions.Load() <= effects.Load() {
			t.Error("effect without fresh decision")
		}
		effects.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("X-Forwarded-Host") != "" {
			t.Error("caller changed destination")
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	defer receiver.Close()
	h, store, _ := fixture(t, receiver.URL+"/v1/chat/completions", func(_ context.Context, r cf.Request) (req.Action, error) {
		decisions.Add(1)
		if r.MASID != "mas" || r.SourceAgentID != "source" || r.DestinationAgentID != "provider-id" || r.TraceID != strings.Repeat("1", 32) || r.SpanID != strings.Repeat("3", 16) {
			t.Error("identity or activity binding differs")
		}
		if _, err := cf.ValidateExtra(r.Extra); err != nil {
			t.Error(err)
		}
		return req.ActionAllow, nil
	})
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		r := request()
		r.Header.Set("X-Forwarded-Host", "evil")
		h.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "synthetic") {
			t.Fatalf("reply %d %s", w.Code, w.Body)
		}
	}
	if effects.Load() != 2 || decisions.Load() != 2 || len(store.values) != 2 || store.values[1].UpstreamInvocation != req.UpstreamCompleted {
		t.Fatal("wrong effect/decision/audit counts")
	}
}
func TestProviderDenialsHaveZeroReceiverEffects(t *testing.T) {
	var effects atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { effects.Add(1) }))
	defer receiver.Close()
	for _, tc := range []struct {
		name   string
		action req.Action
		err    error
		code   int
	}{{"block", req.ActionBlock, nil, 403}, {"outage", "", errors.New("unavailable"), 503}, {"timeout", "", context.DeadlineExceeded, 503}, {"unsupported", req.Action("modify"), nil, 503}} {
		t.Run(tc.name, func(t *testing.T) {
			h, store, _ := fixture(t, receiver.URL+"/v1/chat/completions", func(context.Context, cf.Request) (req.Action, error) { return tc.action, tc.err })
			w := httptest.NewRecorder()
			h.ServeHTTP(w, request())
			if w.Code != tc.code || effects.Load() != 0 || len(store.values) != 1 || store.values[0].UpstreamInvocation != req.UpstreamNotCalled {
				t.Fatalf("denial %d effects %d", w.Code, effects.Load())
			}
		})
	}
}
func TestProviderRejectsUnconfiguredAndAmbiguousRequestsBeforeCF(t *testing.T) {
	var decisions atomic.Int32
	h, _, _ := fixture(t, "https://provider.example/v1/chat/completions", func(context.Context, cf.Request) (req.Action, error) { decisions.Add(1); return req.ActionAllow, nil })
	cases := map[string]func(*http.Request){"path": func(r *http.Request) { r.URL.Path = "/anything" }, "method": func(r *http.Request) { r.Method = "GET" }, "connect": func(r *http.Request) { r.Method = "CONNECT" }, "absolute": func(r *http.Request) { r.URL.Scheme = "https"; r.URL.Host = "evil.example" }, "host": func(r *http.Request) { r.Host = "evil" }, "query": func(r *http.Request) { r.URL.RawQuery = "url=http://evil" }, "empty-query": func(r *http.Request) { r.URL.ForceQuery = true }, "encoded": func(r *http.Request) { r.URL.RawPath = "/providers/%2e%2e" }, "missing-reference": func(r *http.Request) { r.Header.Del("Traceparent") }, "bad-reference": func(r *http.Request) { r.Header.Set("Traceparent", "bad") }, "duplicate-reference": func(r *http.Request) { r.Header.Add("Traceparent", parent) }, "duplicate-auth": func(r *http.Request) { r.Header.Add("Authorization", "a"); r.Header.Add("Authorization", "b") }, "hop-header": func(r *http.Request) { r.Header.Set("Connection", "Authorization") }, "upgrade": func(r *http.Request) { r.Header.Set("Upgrade", "websocket") }, "oversized": func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader(strings.Repeat("a", 1025))) }}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := request()
			mutate(r)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code < 400 || decisions.Load() != 0 {
				t.Fatalf("request admitted: %d", w.Code)
			}
		})
	}
}
func TestProviderRevocationInvalidatesHeldAllow(t *testing.T) {
	var effects atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { effects.Add(1) }))
	defer receiver.Close()
	var path string
	h, store, p := fixture(t, receiver.URL+"/v1/chat/completions", func(context.Context, cf.Request) (req.Action, error) {
		state(t, path, 2, true)
		return req.ActionAllow, nil
	})
	path = p
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request())
	if w.Code != 503 || effects.Load() != 0 || store.values[0].ReturnedDisposition != req.ActionAllow || store.values[0].UpstreamInvocation != req.UpstreamNotCalled {
		t.Fatal("held ALLOW survived retirement")
	}
}
func TestProviderNeverFollowsRedirect(t *testing.T) {
	var effects atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { effects.Add(1) }))
	defer sink.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, sink.URL, 307) }))
	defer redirect.Close()
	h, _, _ := fixture(t, redirect.URL+"/redirect", func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request())
	if w.Code != 502 || effects.Load() != 0 || w.Header().Get("Location") != "" {
		t.Fatal("redirect escaped configured endpoint")
	}
}
func TestProviderUnixSocketLifecycle(t *testing.T) {
	dir, err := os.MkdirTemp("", "ioc-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "http.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- provider.Serve(ctx, path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm() == 0660 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket not ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := provider.Serve(ctx, path, http.NotFoundHandler()); err == nil {
		t.Fatal("stole live socket")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	response, err := client.Get("http://provider.local/")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("shutdown failed")
	}
}

func TestProviderRejectsUntrustedTLSWithoutReceiverEffect(t *testing.T) {
	var effects atomic.Int32
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { effects.Add(1) }))
	defer receiver.Close()
	h, _, _ := fixture(t, receiver.URL+"/v1/chat/completions", func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request())
	if w.Code != 502 || effects.Load() != 0 {
		t.Fatal("untrusted provider certificate accepted")
	}
}

func TestProviderCanceledCallerNeverReachesReceiver(t *testing.T) {
	var effects atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { effects.Add(1) }))
	defer receiver.Close()
	ctx, cancel := context.WithCancel(context.Background())
	h, _, _ := fixture(t, receiver.URL+"/v1/chat/completions", func(context.Context, cf.Request) (req.Action, error) { cancel(); return req.ActionAllow, nil })
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request().WithContext(ctx))
	if w.Code != 503 || effects.Load() != 0 {
		t.Fatal("canceled call sent")
	}
}

func TestProviderTrustedTLSWithHTTP2ALPN(t *testing.T) {
	var effects atomic.Int32
	receiver := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		effects.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	receiver.EnableHTTP2 = true
	receiver.StartTLS()
	defer receiver.Close()
	roots := x509.NewCertPool()
	roots.AddCert(receiver.Certificate())
	original := http.DefaultTransport
	transport := original.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, NextProtos: []string{"h2", "http/1.1"}, MinVersion: tls.VersionTLS12}
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = original; transport.CloseIdleConnections() })
	h, _, _ := fixture(t, receiver.URL+"/v1/chat/completions", func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	defer h.Close()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request())
	if w.Code != http.StatusOK || effects.Load() != 1 {
		t.Fatalf("trusted TLS provider with HTTP/2 ALPN failed: status=%d effects=%d", w.Code, effects.Load())
	}
}
