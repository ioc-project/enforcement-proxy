// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/diagnostics"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func Run(ctx context.Context, getenv func(string) string) error {
	runtime, err := runtimeconfig.FromEnv(getenv)
	if err != nil {
		return err
	}
	if runtime.FailurePosture != mediation.FailClosed || runtime.CF.Timeout >= 4*time.Second {
		return errors.New("provider requires fail_closed and CF timeout below 4s")
	}
	file, err := os.Open("/credentials/provider.json")
	if err != nil {
		return err
	}
	config, err := configuration.Read(file)
	_ = file.Close()
	if err != nil {
		return err
	}
	gate, err := config.Activation.New()
	if err != nil {
		return err
	}
	if closer, ok := gate.(interface{ Close() error }); ok {
		defer closer.Close()
	}
	client := cf.NewRetryingClient(runtime.CF)
	defer client.Close()
	deliveryCtx, cancelDelivery := context.WithCancel(context.Background())
	defer cancelDelivery()
	delivery, err := auditdelivery.New(deliveryCtx, client, runtime.AuditQueueCapacity, runtime.AuditRPCTimeout, new(diagnostics.DeliveryMetrics))
	if err != nil {
		return err
	}
	defer delivery.Close()
	publisher := NewPublisher(nil)
	defer publisher.Close()
	handler, err := New(config, mediation.Service{CF: client, Store: delivery, Capture: runtime.Capture, FailurePosture: mediation.FailClosed}, gate, nil, runtime.MaxMediatedBodyBytes, publisher)
	if err != nil {
		return err
	}
	defer handler.Close()
	return Serve(ctx, configuration.Socket, handler)
}

// Serve binds only a private Unix socket. The application mounts its directory read-only.
func Serve(ctx context.Context, path string, handler http.Handler) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("provider IPC path is not a socket")
		}
		connection, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			connection.Close()
			return errors.New("provider IPC socket already owned")
		}
		// Only an abandoned socket can be removed, never a live or inaccessible endpoint.
		var op *net.OpError
		if !errors.As(err, &op) || !errors.Is(err, os.ErrNotExist) && !isRefused(err) {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(path, 0660); err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 125 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		_ = server.Close()
	}
	err = <-done
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func CheckHealth() error {
	c, err := net.DialTimeout("unix", configuration.Socket, time.Second)
	if err != nil {
		return err
	}
	return c.Close()
}
