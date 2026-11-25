// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	cfaudit "github.com/ioc-project/cognition-fabric/cfn/pkg/audit"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	cfpb "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	openshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type runtimeCF struct {
	cfpb.UnimplementedEnforcementServer
	records chan *cfpb.AuditRecord
}

func (runtimeCF) GetDisposition(context.Context, *cfpb.GetDispositionRequest) (*cfpb.GetDispositionResponse, error) {
	return &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}, nil
}

func grpcEndpoint(t *testing.T, register func(*grpc.Server)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	register(s)
	go s.Serve(l)
	t.Cleanup(s.Stop)
	return l.Addr().String()
}

func (c runtimeCF) AppendAuditRecord(ctx context.Context, r *cfpb.AppendAuditRecordRequest) (*cfpb.AppendAuditRecordResponse, error) {
	if err := cfaudit.ValidateProxyRecord(r.GetRecord()); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	select {
	case c.records <- r.Record:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &cfpb.AppendAuditRecordResponse{AuditRecordId: r.Record.AuditRecordId}, nil
}

func TestRuntimeTLSJWTAuthorizationWithCFNAudit(t *testing.T) {
	_, jwtKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	boundConfig := support.FixtureConfig()
	dir := t.TempDir()
	write := func(name string, raw []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, public, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile := write("service.pem", certPEM)
	keyFile := write("key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	jwtDER, err := x509.MarshalPKIXPublicKey(jwtKey.Public())
	if err != nil {
		t.Fatal(err)
	}
	boundConfig.PublicKeyFile = write("gateway-public.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: jwtDER}))
	activation, _ := json.Marshal(runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)})
	boundConfig.Activation = &runtimegate.Reference{Path: write("control.json", activation), Epoch: "epoch", Generation: "generation"}
	config, _ := json.Marshal(boundConfig)
	records := make(chan *cfpb.AuditRecord, 1)
	cfAddress := grpcEndpoint(t, func(s *grpc.Server) { cfpb.RegisterEnforcementServer(s, runtimeCF{records: records}) })
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	probe.Close()
	values := map[string]string{"CF_ENFORCEMENT_ADDRESS": cfAddress, "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true", "CF_ENFORCEMENT_TIMEOUT": "100ms", "MAX_MEDIATED_BODY_BYTES": "4096", "AUDIT_CAPTURE_MAX_BYTES": "64", "AUDIT_REDACT_PATTERNS": "[]", "ENFORCEMENT_FAILURE_POSTURE": "fail_closed", "OPENSHELL_MIDDLEWARE_TIMEOUT": "500ms", "OPENSHELL_MIDDLEWARE_CONFIG": write("middleware.json", config), "OPENSHELL_MIDDLEWARE_TLS_CERT_FILE": certFile, "OPENSHELL_MIDDLEWARE_TLS_KEY_FILE": keyFile, "OPENSHELL_MIDDLEWARE_TLS_CA_FILE": certFile, "OPENSHELL_MIDDLEWARE_ADDRESS": address, "OPENSHELL_MIDDLEWARE_HEALTH_ADDRESS": address}
	getenv := func(k string) string { return values[k] }
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- openshell.Run(ctx, getenv) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	deadline := time.Now().Add(4 * time.Second)
	for openshell.CheckHealth(getenv) != nil {
		if time.Now().After(deadline) {
			t.Fatal("TLS middleware did not become healthy")
		}
		time.Sleep(10 * time.Millisecond)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool})))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	callCtx, cancel := context.WithTimeout(metadata.NewOutgoingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+support.Token(jwtKey, nil))), time.Second)
	defer cancel()
	result, err := pb.NewSupervisorMiddlewareClient(conn).EvaluateHttpRequest(callCtx, support.Request("real-rpc"))
	if err != nil || result.Decision != pb.Decision_DECISION_ALLOW {
		t.Fatal(result, err)
	}
	select {
	case record := <-records:
		if record.GetMiddlewareAuthorization() == nil || record.GetReturnedDisposition() != cfpb.DispositionAction_DISPOSITION_ACTION_ALLOW || record.GetUpstreamInvocation() != cfpb.UpstreamInvocationState_UPSTREAM_INVOCATION_STATE_UNSPECIFIED {
			t.Fatalf("invalid authorization evidence: %v", record)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("middleware authorization did not reach CFN append")
	}
}
