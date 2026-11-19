// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

// KubernetesConfig selects one protected binding and the kubelet's actual Pod
// UID. Token and CA projections are mounted only into the trusted adapter.
type KubernetesConfig struct {
	Namespace  string `json:"namespace"`
	Binding    string `json:"binding"`
	BindingUID string `json:"binding_uid"`
	Epoch      string `json:"epoch"`
	Generation string `json:"generation"`
	PodUIDPath string `json:"pod_uid_path"`
	TokenPath  string `json:"token_path"`
	CAPath     string `json:"ca_path,omitempty"`
	Server     string `json:"server,omitempty"`
}

// KubernetesGrant is public, controller-owned activation state. Each Pod has
// been individually qualified; future replicas cannot inherit its grant.
type KubernetesGrant struct {
	State
	Pods map[string][]string `json:"pods"`
}

type KubernetesGate struct {
	mu                   sync.Mutex
	cfg                  KubernetesConfig
	client               *http.Client
	cancel               context.CancelFunc
	now                  func() time.Time
	done                 chan struct{}
	observed             KubernetesGrant
	deadline             time.Time
	active               bool
	lastObservationCause string
	invalidations        uint64
}

func NewKubernetes(cfg KubernetesConfig) (*KubernetesGate, error) {
	if cfg.Server == "" {
		host := os.Getenv("KUBERNETES_SERVICE_HOST")
		port := os.Getenv("KUBERNETES_SERVICE_PORT_HTTPS")
		if port == "" {
			port = "443"
		}
		if host == "" {
			return nil, errors.New("Kubernetes API endpoint is required")
		}
		cfg.Server = "https://" + net.JoinHostPort(host, port)
	}
	roots := x509.NewCertPool()
	raw, err := os.ReadFile(cfg.CAPath)
	if err != nil || !roots.AppendCertsFromPEM(raw) {
		return nil, errors.New("Kubernetes API trust projection is unavailable")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, Proxy: nil, MaxIdleConnsPerHost: 1, IdleConnTimeout: 10 * time.Second}
	return NewKubernetesWithClient(cfg, &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("Kubernetes API redirects are forbidden")
	}}, time.Second)
}

// NewKubernetesWithClient uses host-owned HTTP transport and refresh cadence.
// An optional clock controls observations; the default is time.Now.
func NewKubernetesWithClient(cfg KubernetesConfig, client *http.Client, interval time.Duration, clocks ...func() time.Time) (*KubernetesGate, error) {
	if client == nil {
		return nil, errors.New("Kubernetes activation requires an HTTP client")
	}
	u, err := url.Parse(cfg.Server)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || !safeAPIName(cfg.Namespace) || !safeAPIName(cfg.Binding) || cfg.BindingUID == "" || cfg.Epoch == "" || cfg.Generation == "" || !filepath.IsAbs(cfg.PodUIDPath) || !filepath.IsAbs(cfg.TokenPath) || interval <= 0 {
		return nil, errors.New("Kubernetes activation requires an exact protected binding and Pod projection")
	}
	now := time.Now
	if len(clocks) > 0 && clocks[0] != nil {
		now = clocks[0]
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &KubernetesGate{now: now, cfg: cfg, client: client, cancel: cancel, done: make(chan struct{}), invalidations: 1}
	go func() {
		defer close(g.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		// Parsing a configuration never performs a network call on an Envoy worker.
		// Initial activation is unavailable until the first complete observation.
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = g.Refresh(ctx)
			}
		}
	}()
	return g, nil
}
func safeAPIName(s string) bool {
	return s != "" && !strings.ContainsAny(s, "/\\?#% \t\r\n") && s != "." && s != ".."
}

// Refresh reads one authoritative activation observation with the existing bounded request budget.
func (g *KubernetesGate) Refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err := g.observe(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		g.invalidateLocked()
		cause := "observation"
		if rejected, ok := err.(kubernetesObservationError); ok {
			cause = string(rejected)
		}
		if cause != g.lastObservationCause {
			slog.Warn("Kubernetes activation observation rejected", "stage", "runtime_activation.observation_rejected", "cause", cause, "namespace", g.cfg.Namespace, "binding", g.cfg.Binding)
		}
		g.lastObservationCause = cause
		return ErrInactive
	}
	g.lastObservationCause = ""
	return nil
}

// These internal categories never expose transport errors, response bodies or
// projection paths. Refresh retains the public ErrInactive contract.
type kubernetesObservationError string

func (kubernetesObservationError) Error() string     { return ErrInactive.Error() }
func rejectKubernetesObservation(cause string) error { return kubernetesObservationError(cause) }

func (g *KubernetesGate) observe(ctx context.Context) error {
	token, err := os.ReadFile(g.cfg.TokenPath)
	if err != nil || len(token) > 16384 {
		return rejectKubernetesObservation("token_projection")
	}
	uid, err := os.ReadFile(g.cfg.PodUIDPath)
	if err != nil || len(uid) > 1024 {
		return rejectKubernetesObservation("pod_projection")
	}
	podUID := strings.TrimSpace(string(uid))
	if podUID == "" {
		return rejectKubernetesObservation("pod_projection")
	}
	endpoint := fmt.Sprintf("%s/apis/ioc.cisco.com/v1alpha1/namespaces/%s/mediationbindings/%s", g.cfg.Server, g.cfg.Namespace, g.cfg.Binding)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return rejectKubernetesObservation("api_request")
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	resp, err := g.client.Do(req)
	if err != nil {
		cause := "api_transport"
		var timedOut net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &timedOut) && timedOut.Timeout()) {
			cause = "api_timeout"
		}
		return rejectKubernetesObservation(cause)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return rejectKubernetesObservation("api_status")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		return rejectKubernetesObservation("api_response")
	}
	var binding struct {
		Metadata struct {
			UID               string          `json:"uid"`
			DeletionTimestamp json.RawMessage `json:"deletionTimestamp"`
		} `json:"metadata"`
		Status struct {
			Gate KubernetesGrant `json:"runtimeGate"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &binding) != nil || binding.Metadata.UID != g.cfg.BindingUID ||
		(len(binding.Metadata.DeletionTimestamp) != 0 && string(binding.Metadata.DeletionTimestamp) != "null") {
		return rejectKubernetesObservation("binding_identity")
	}
	grant := binding.Status.Gate
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if grant.Revision == 0 || grant.Revision < g.observed.Revision {
		return rejectKubernetesObservation("revision_rollback")
	}
	if grant.Revision == g.observed.Revision {
		if !reflect.DeepEqual(grant, g.observed) {
			g.invalidateLocked()
			return rejectKubernetesObservation("revision_mutation")
		}
		// An unchanged API response cannot renew either deadline or a revoked state.
		if !now.Before(g.deadline) || !now.Before(grant.ExpiresAt) {
			return rejectKubernetesObservation("lease_expired")
		}
		if !g.active {
			return rejectKubernetesObservation("awaiting_renewal")
		}
		return nil
	}
	g.observed = grant
	g.active = !grant.Revoked && grant.Epoch == g.cfg.Epoch && grant.Generation == g.cfg.Generation && len(grant.Pods[podUID]) > 0 && now.Before(grant.ExpiresAt)
	remaining := grant.ExpiresAt.Sub(now)
	if remaining > DefaultMaxLease {
		remaining = DefaultMaxLease
	}
	g.deadline = now.Add(remaining)
	if !g.active {
		cause := "pod_not_admitted"
		switch {
		case grant.Revoked:
			cause = "revoked"
		case grant.Epoch != g.cfg.Epoch:
			cause = "epoch_mismatch"
		case grant.Generation != g.cfg.Generation:
			cause = "generation_mismatch"
		case !now.Before(grant.ExpiresAt):
			cause = "lease_expired"
		}
		return rejectKubernetesObservation(cause)
	}
	return nil
}
func (g *KubernetesGate) Check() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.checkLocked()
}
func (g *KubernetesGate) invalidateLocked() {
	g.active = false
	if g.invalidations != 0 {
		g.invalidations++
	}
}
func (g *KubernetesGate) checkLocked() error {
	if g.invalidations == 0 || !g.active || !g.now().Before(g.deadline) || !g.now().Before(g.observed.ExpiresAt) {
		g.invalidateLocked()
		return ErrInactive
	}
	return nil
}
func (g *KubernetesGate) Close() error {
	g.cancel()
	<-g.done
	g.mu.Lock()
	g.invalidateLocked()
	g.mu.Unlock()
	if t, ok := g.client.Transport.(interface{ CloseIdleConnections() }); ok {
		t.CloseIdleConnections()
	}
	return nil
}
