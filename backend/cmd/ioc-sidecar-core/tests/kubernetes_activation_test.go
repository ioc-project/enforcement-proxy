// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-sidecar-core/internal/host"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type countedActivation struct{ closes atomic.Int32 }

func (*countedActivation) Check() error                 { return nil }
func (*countedActivation) Checkpoint() (uint64, error)  { return 1, nil }
func (*countedActivation) CheckCheckpoint(uint64) error { return nil }
func (*countedActivation) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, nil
}
func (g *countedActivation) Close() error { g.closes.Add(1); return nil }

func activationPoolConfig() runtimegate.KubernetesConfig {
	return runtimegate.KubernetesConfig{Namespace: "team", Binding: "binding", BindingUID: "binding-uid", Epoch: "epoch", Generation: "generation", PodUIDPath: "/pod/uid", TokenPath: "/api/token", CAPath: "/api/ca", Server: "https://api:443"}
}

func TestKubernetesActivationPoolSharesConcurrentExactConfigAndSeparatesReferenceClose(t *testing.T) {
	var constructed atomic.Int32
	underlying := &countedActivation{}
	pool := host.NewKubernetesActivationPool(func(runtimegate.KubernetesConfig) (host.KubernetesActivation, error) {
		constructed.Add(1)
		return underlying, nil
	})
	const count = 64
	refs := make([]host.KubernetesActivation, count)
	var group sync.WaitGroup
	for index := range refs {
		group.Add(1)
		go func() {
			defer group.Done()
			var err error
			refs[index], err = pool.Acquire(activationPoolConfig())
			if err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	if constructed.Load() != 1 {
		t.Fatalf("constructed %d pollers", constructed.Load())
	}
	held, err := runtimegate.Begin(refs[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := refs[0].Close(); err != nil {
		t.Fatal(err)
	}
	if err := held.Check(refs[0]); err == nil {
		t.Fatal("closed HCM reference released held admission")
	}
	if err := refs[0].Check(); err == nil {
		t.Fatal("closed HCM reference remains active")
	}
	if _, err := refs[0].Grant(); err == nil {
		t.Fatal("closed HCM reference exposes proof")
	}
	if _, err := refs[0].Checkpoint(); err == nil {
		t.Fatal("closed HCM reference exposes checkpoint")
	}
	if refs[1].Check() != nil || underlying.closes.Load() != 0 {
		t.Fatal("closing one HCM affected live sibling")
	}
	for _, ref := range refs {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := ref.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	if underlying.closes.Load() != 1 {
		t.Fatalf("last-close tore down underlying %d times", underlying.closes.Load())
	}
}

func TestKubernetesActivationPoolNeverSharesDifferentIdentityGenerationOrTransport(t *testing.T) {
	for _, mutate := range []func(*runtimegate.KubernetesConfig){
		func(c *runtimegate.KubernetesConfig) { c.Namespace = "other" }, func(c *runtimegate.KubernetesConfig) { c.Binding = "other" },
		func(c *runtimegate.KubernetesConfig) { c.BindingUID = "other" }, func(c *runtimegate.KubernetesConfig) { c.Epoch = "other" },
		func(c *runtimegate.KubernetesConfig) { c.Generation = "other" }, func(c *runtimegate.KubernetesConfig) { c.PodUIDPath = "/other/uid" },
		func(c *runtimegate.KubernetesConfig) { c.TokenPath = "/other/token" }, func(c *runtimegate.KubernetesConfig) { c.CAPath = "/other/ca" },
		func(c *runtimegate.KubernetesConfig) { c.Server = "https://other:443" },
	} {
		calls := 0
		pool := host.NewKubernetesActivationPool(func(runtimegate.KubernetesConfig) (host.KubernetesActivation, error) {
			calls++
			return &countedActivation{}, nil
		})
		first, err := pool.Acquire(activationPoolConfig())
		if err != nil {
			t.Fatal(err)
		}
		next := activationPoolConfig()
		mutate(&next)
		second, err := pool.Acquire(next)
		if err != nil {
			t.Fatal(err)
		}
		if calls != 2 {
			t.Fatal("different physical binding/transport reused poller")
		}
		_ = first.Close()
		_ = second.Close()
	}
}

func TestKubernetesActivationPoolKeysResolvedAPIServerAndDoesNotCacheConstructionErrors(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "api")
	t.Setenv("KUBERNETES_SERVICE_PORT_HTTPS", "443")
	calls := 0
	pool := host.NewKubernetesActivationPool(func(runtimegate.KubernetesConfig) (host.KubernetesActivation, error) {
		calls++
		return &countedActivation{}, nil
	})
	first, _ := pool.Acquire(activationPoolConfig())
	defer first.Close()
	implicit := activationPoolConfig()
	implicit.Server = ""
	second, err := pool.Acquire(implicit)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if calls != 1 {
		t.Fatal("same resolved API server created separate pollers")
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", "other")
	third, err := pool.Acquire(implicit)
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	if calls != 2 {
		t.Fatal("changed API server reused old poller")
	}
	failed := host.NewKubernetesActivationPool(func(runtimegate.KubernetesConfig) (host.KubernetesActivation, error) {
		return nil, errors.New("unavailable trust")
	})
	for range 2 {
		if _, err := failed.Acquire(activationPoolConfig()); err == nil {
			t.Fatal("construction failure admitted reference")
		}
	}
}

func TestSharedKubernetesGatePreservesAPIErrorRevocationAndSameRevisionRejection(t *testing.T) {
	var revision atomic.Uint64
	revision.Store(1)
	var unavailable atomic.Bool
	expires := time.Now().Add(20 * time.Second).UTC().Format(time.RFC3339Nano)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"uid": "binding-uid"}, "status": map[string]any{"runtimeGate": map[string]any{"epoch": "epoch", "generation": "generation", "revision": revision.Load(), "revoked": false, "expires_at": expires, "pods": map[string]any{"pod-uid": []string{"10.0.0.2"}}}}})
	}))
	defer server.Close()
	dir := t.TempDir()
	cfg := activationPoolConfig()
	cfg.Server = server.URL
	cfg.PodUIDPath = filepath.Join(dir, "uid")
	cfg.TokenPath = filepath.Join(dir, "token")
	if err := os.WriteFile(cfg.PodUIDPath, []byte("pod-uid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.TokenPath, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	var underlying *runtimegate.KubernetesGate
	constructs := 0
	pool := host.NewKubernetesActivationPool(func(c runtimegate.KubernetesConfig) (host.KubernetesActivation, error) {
		constructs++
		var err error
		underlying, err = runtimegate.NewKubernetesWithClient(c, server.Client(), time.Hour)
		return underlying, err
	})
	first, err := pool.Acquire(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := underlying.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	held, err := runtimegate.Begin(first)
	if err != nil {
		t.Fatal(err)
	}
	unavailable.Store(true)
	if err := underlying.Refresh(context.Background()); err == nil {
		t.Fatal("API error accepted")
	}
	second, err := pool.Acquire(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if constructs != 1 || second.Check() == nil || held.Check(first) == nil {
		t.Fatal("new HCM reset failed underlying observation")
	}
	unavailable.Store(false)
	if err := underlying.Refresh(context.Background()); err == nil {
		t.Fatal("same revision reactivated failed shared gate")
	}
	revision.Store(2)
	if err := underlying.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if second.Check() != nil || held.Check(first) == nil {
		t.Fatal("renewal revived stale held admission or failed fresh sibling")
	}
	fresh, err := runtimegate.Begin(second)
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	if fresh.Check(second) != nil {
		t.Fatal("closing sibling revoked valid held admission")
	}
}
