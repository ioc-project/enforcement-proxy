// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package maslab

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/transporttls"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type deliveryMetrics struct{}

func (deliveryMetrics) Dropped(n int64)       { slog.Warn("MasLab audit records dropped", "count", n) }
func (deliveryMetrics) DeliveryFailure()      { slog.Warn("MasLab audit delivery failed") }
func (deliveryMetrics) QueueDepth(n int64)    { slog.Debug("MasLab audit queue", "depth", n) }
func (deliveryMetrics) QueueCapacity(n int64) { slog.Info("MasLab audit queue", "capacity", n) }

// Run owns one protected CF connection and audit queue for the listener lifetime.
func Run(ctx context.Context, getenv func(string) string) error {
	runtime, err := runtimeconfig.ConnectionFromEnv(getenv)
	if err != nil {
		return err
	}
	if raw := strings.TrimSpace(getenv("BOUNDARY_ACTIVITY_ENABLED")); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("BOUNDARY_ACTIVITY_ENABLED must be a boolean")
		}
		if enabled {
			return fmt.Errorf("BOUNDARY_ACTIVITY_ENABLED is unsupported by the MasLab adapter; the caller publishes proposed activities")
		}
	}
	if posture := strings.TrimSpace(getenv("ENFORCEMENT_FAILURE_POSTURE")); posture != "" && posture != string(mediation.FailClosed) {
		return fmt.Errorf("ENFORCEMENT_FAILURE_POSTURE must be fail_closed for the MasLab adapter")
	}
	for _, key := range []string{"MASLAB_ADAPTER_CONFIG", "MASLAB_ADAPTER_TLS_CA_FILE", "MASLAB_ADAPTER_TLS_CERT_FILE", "MASLAB_ADAPTER_TLS_KEY_FILE"} {
		if strings.TrimSpace(getenv(key)) == "" {
			return fmt.Errorf("%s is required", key)
		}
	}
	timeout := 30 * time.Second
	if raw := getenv("MASLAB_ADAPTER_TIMEOUT"); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil {
			return fmt.Errorf("MASLAB_ADAPTER_TIMEOUT: %w", err)
		}
	}
	if timeout <= runtime.CF.Timeout || timeout > time.Minute {
		return fmt.Errorf("MASLAB_ADAPTER_TIMEOUT must exceed CF_ENFORCEMENT_TIMEOUT and be at most 1m")
	}
	file, err := os.Open(strings.TrimSpace(getenv("MASLAB_ADAPTER_CONFIG")))
	if err != nil {
		return fmt.Errorf("MASLAB_ADAPTER_CONFIG: %w", err)
	}
	config, err := ReadConfig(file)
	_ = file.Close()
	if err != nil {
		return fmt.Errorf("MASLAB_ADAPTER_CONFIG: %w", err)
	}
	tlsConfig, err := transporttls.ServerTLSConfig(getenv("MASLAB_ADAPTER_TLS_CA_FILE"), getenv("MASLAB_ADAPTER_TLS_CERT_FILE"), getenv("MASLAB_ADAPTER_TLS_KEY_FILE"))
	if err != nil {
		return fmt.Errorf("MASLAB_ADAPTER_TLS_CA_FILE/MASLAB_ADAPTER_TLS_CERT_FILE/MASLAB_ADAPTER_TLS_KEY_FILE: %w", err)
	}
	client := cf.NewRetryingClient(runtime.CF)
	defer func() { _ = client.Close() }()
	deliveryCtx, stopDelivery := context.WithCancel(context.Background())
	defer stopDelivery()
	delivery, err := auditdelivery.New(deliveryCtx, client, runtime.AuditQueueCapacity, runtime.AuditRPCTimeout, deliveryMetrics{})
	if err != nil {
		return err
	}
	defer func() { _ = delivery.Close() }()
	handler, err := NewHandler(config, mediation.Service{CF: client, Store: delivery, FailurePosture: mediation.FailClosed}, timeout)
	if err != nil {
		return err
	}
	address := getenv("MASLAB_ADAPTER_ADDRESS")
	if address == "" {
		address = "127.0.0.1:8444"
	}
	server := &http.Server{
		Addr: address, TLSConfig: tlsConfig, Handler: handler,
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: timeout + 5*time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10,
		BaseContext:    func(net.Listener) context.Context { return ctx },
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServeTLS("", "") }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
