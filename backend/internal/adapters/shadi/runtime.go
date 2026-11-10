// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/diagnostics"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/transporttls"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

const evaluationDeadline = 4 * time.Second

// Run owns one CF connection and one bounded delivery for the listener's lifetime.
func Run(ctx context.Context, getenv func(string) string) error {
	runtime, err := runtimeconfig.FromEnv(getenv)
	if err != nil {
		return err
	}
	if runtime.FailurePosture != mediation.FailClosed || runtime.CF.Timeout >= evaluationDeadline {
		return fmt.Errorf("sender verifier requires fail_closed and CF_ENFORCEMENT_TIMEOUT below 4s")
	}
	file, err := os.Open(getenv("SHADI_VERIFIER_CONFIG"))
	if err != nil {
		return err
	}
	config, err := ReadConfig(file)
	_ = file.Close()
	if err != nil {
		return err
	}
	tlsConfig, err := transporttls.ServerTLSConfig(getenv("SHADI_VERIFIER_TLS_CA_FILE"), getenv("SHADI_VERIFIER_TLS_CERT_FILE"), getenv("SHADI_VERIFIER_TLS_KEY_FILE"))
	if err != nil {
		return err
	}
	client := cf.NewRetryingClient(runtime.CF)
	defer client.Close()
	deliveryCtx, stopDelivery := context.WithCancel(context.Background())
	defer stopDelivery()
	metrics := new(diagnostics.DeliveryMetrics)
	delivery, err := auditdelivery.New(deliveryCtx, client, runtime.AuditQueueCapacity, runtime.AuditRPCTimeout, metrics)
	if err != nil {
		return err
	}
	defer delivery.Close()
	core := mediation.Service{CF: client, Store: delivery, Capture: runtime.Capture, FailurePosture: runtime.FailurePosture}
	handler, err := NewHandler(config, core, runtime.MaxMediatedBodyBytes, evaluationDeadline)
	if err != nil {
		return err
	}
	defer handler.Close()
	address := getenv("SHADI_VERIFIER_ADDRESS")
	if address == "" {
		address = ":8443"
	}
	// Metrics carry no identities or content and share the private mTLS listener.
	mux := http.NewServeMux()
	mux.Handle("/metrics", metrics)
	mux.Handle("/", handler)
	server := &http.Server{Addr: address, TLSConfig: tlsConfig, Handler: mux, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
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

func CheckHealth(getenv func(string) string) error { return diagnostics.CheckHealth(getenv) }
