// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshellmiddleware

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditjournal"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func Run(ctx context.Context, getenv func(string) string) error {
	runtime, err := runtimeconfig.FromEnv(getenv)
	if err != nil {
		return err
	}
	timeout := 3 * time.Second
	if value := getenv("OPENSHELL_MIDDLEWARE_TIMEOUT"); value != "" {
		timeout, err = time.ParseDuration(value)
		if err != nil {
			return err
		}
	}
	if timeout <= runtime.CF.Timeout || timeout > 30*time.Second || runtime.FailurePosture != mediation.FailClosed {
		return errors.New("OpenShell requires fail_closed and CF deadline below middleware timeout (at most 30s)")
	}
	file, err := os.Open(getenv("OPENSHELL_MIDDLEWARE_CONFIG"))
	if err != nil {
		return err
	}
	config, err := ReadConfig(file)
	file.Close()
	if err != nil {
		return err
	}
	key, err := os.ReadFile(config.PublicKeyFile)
	if err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(getenv("OPENSHELL_MIDDLEWARE_TLS_CERT_FILE"), getenv("OPENSHELL_MIDDLEWARE_TLS_KEY_FILE"))
	if err != nil {
		return err
	}
	journalCtx, stopJournal := context.WithCancel(context.Background())
	defer stopJournal()
	journal, err := auditjournal.DialAuditJournal(journalCtx, runtime.AuditJournalAddress, runtime.AuditJournalQueueCapacity, runtime.AuditJournalRPCTimeout, new(journalMetrics), runtime.AuditJournalTLS, runtime.AuditJournalAllowInsecureLocal)
	if err != nil {
		return err
	}
	defer journal.Close()
	client := cf.NewRetryingClient(runtime.CF)
	defer client.Close()
	core := mediation.Service{CF: client, Store: journal, Capture: runtime.Capture, FailurePosture: runtime.FailurePosture}
	handler, err := NewHandler(config, core, key, runtime.MaxMediatedBodyBytes, timeout)
	if err != nil {
		return err
	}
	if closer, ok := handler.gate.(interface{ Close() error }); ok {
		defer closer.Close()
	}
	address := getenv("OPENSHELL_MIDDLEWARE_ADDRESS")
	if address == "" {
		address = ":15090"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	// Leave stream capacity for request decisions while the separately bounded
	// response pool is occupied by long-lived upstream streams.
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}})), grpc.MaxRecvMsgSize(MaxPlatformBodyBytes+256<<10), grpc.MaxSendMsgSize(256<<10), grpc.MaxConcurrentStreams(96))
	pb.RegisterSupervisorMiddlewareServer(server, handler)
	pb.RegisterHttpResponsePreReturnServer(server, handler)
	ready := health.NewServer()
	ready.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, ready)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		ready.Shutdown()
		stopped := make(chan struct{})
		go func() { server.GracefulStop(); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			server.Stop()
			<-stopped
		}
		return <-done
	}
}

func CheckHealth(getenv func(string) string) error {
	root, err := os.ReadFile(getenv("OPENSHELL_MIDDLEWARE_TLS_CA_FILE"))
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(root) {
		return errors.New("invalid middleware CA")
	}
	address := getenv("OPENSHELL_MIDDLEWARE_HEALTH_ADDRESS")
	if address == "" {
		address = "localhost:15090"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: getenv("OPENSHELL_MIDDLEWARE_TLS_SERVER_NAME")})))
	if err != nil {
		return err
	}
	defer conn.Close()
	response, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		return err
	}
	if response.Status != healthpb.HealthCheckResponse_SERVING {
		return errors.New("middleware is not serving")
	}
	return nil
}
