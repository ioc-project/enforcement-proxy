// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package host

import (
	"errors"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"net"
	"os"
	"sync"
)

// KubernetesActivation retains the underlying gate's proof/invalidation contract.
type KubernetesActivation interface {
	Check() error
	Checkpoint() (uint64, error)
	CheckCheckpoint(uint64) error
	Grant() (runtimegate.State, error)
	Close() error
}

type sharedKubernetesActivation struct {
	gate       KubernetesActivation
	references int
}

// KubernetesActivationPool shares one poller only for an exact protected config.
// The constructor must not perform network requests on an Envoy worker.
type KubernetesActivationPool struct {
	mu        sync.Mutex
	entries   map[runtimegate.KubernetesConfig]*sharedKubernetesActivation
	construct func(runtimegate.KubernetesConfig) (KubernetesActivation, error)
}

func NewKubernetesActivationPool(construct func(runtimegate.KubernetesConfig) (KubernetesActivation, error)) *KubernetesActivationPool {
	return &KubernetesActivationPool{entries: map[runtimegate.KubernetesConfig]*sharedKubernetesActivation{}, construct: construct}
}

var processKubernetesActivation = NewKubernetesActivationPool(func(cfg runtimegate.KubernetesConfig) (KubernetesActivation, error) {
	return runtimegate.NewKubernetes(cfg)
})

func (p *KubernetesActivationPool) Acquire(cfg runtimegate.KubernetesConfig) (KubernetesActivation, error) {
	// Resolve environment-based server selection before keying the shared entry.
	if cfg.Server == "" {
		host := os.Getenv("KUBERNETES_SERVICE_HOST")
		port := os.Getenv("KUBERNETES_SERVICE_PORT_HTTPS")
		if host == "" {
			return nil, errors.New("Kubernetes API endpoint is required")
		}
		if port == "" {
			port = "443"
		}
		cfg.Server = "https://" + net.JoinHostPort(host, port)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	entry := p.entries[cfg]
	if entry == nil {
		if p.construct == nil {
			return nil, errors.New("Kubernetes activation constructor is required")
		}
		gate, err := p.construct(cfg)
		if err != nil {
			return nil, err
		}
		if gate == nil {
			return nil, errors.New("Kubernetes activation constructor returned no gate")
		}
		entry = &sharedKubernetesActivation{gate: gate}
		p.entries[cfg] = entry
	}
	entry.references++
	return &kubernetesActivationReference{pool: p, cfg: cfg, entry: entry}, nil
}

type kubernetesActivationReference struct {
	mu       sync.RWMutex
	pool     *KubernetesActivationPool
	cfg      runtimegate.KubernetesConfig
	entry    *sharedKubernetesActivation
	closed   bool
	once     sync.Once
	closeErr error
}

func (r *kubernetesActivationReference) Check() error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return runtimegate.ErrInactive
	}
	return r.entry.gate.Check()
}
func (r *kubernetesActivationReference) Checkpoint() (uint64, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return 0, runtimegate.ErrInactive
	}
	return r.entry.gate.Checkpoint()
}
func (r *kubernetesActivationReference) CheckCheckpoint(token uint64) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return runtimegate.ErrInactive
	}
	return r.entry.gate.CheckCheckpoint(token)
}
func (r *kubernetesActivationReference) Grant() (runtimegate.State, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return runtimegate.State{}, runtimegate.ErrInactive
	}
	return r.entry.gate.Grant()
}
func (r *kubernetesActivationReference) Close() error {
	r.once.Do(func() {
		r.mu.Lock()
		r.closed = true
		r.mu.Unlock()
		r.pool.mu.Lock()
		r.entry.references--
		last := r.entry.references == 0
		if last {
			delete(r.pool.entries, r.cfg)
		}
		r.pool.mu.Unlock()
		// No reference can use this gate after last-close. Teardown may wait for its
		// bounded HTTP request, so never hold the process pool mutex while closing.
		if last {
			r.closeErr = r.entry.gate.Close()
		}
	})
	return r.closeErr
}
