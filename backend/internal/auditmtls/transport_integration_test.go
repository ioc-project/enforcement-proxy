// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package auditmtls

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/server/ioc/proxy/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

const journalTestServerName = "journal.test"

// TestDeployedJournalMTLSAuthorization probes an explicitly forwarded real journal.
// The empty append deliberately reaches validation without writing synthetic data.
// Deployed Envoy delivery and persistence are qualified separately by NOA.
func TestDeployedJournalMTLSAuthorization(t *testing.T) {
	address := os.Getenv("TEST_DEPLOYED_JOURNAL_ADDRESS")
	if address == "" {
		t.Skip("set TEST_DEPLOYED_JOURNAL_ADDRESS and TEST_DEPLOYED_JOURNAL_PKI for the isolated deployed journal")
	}
	directory := os.Getenv("TEST_DEPLOYED_JOURNAL_PKI")
	if directory == "" {
		t.Fatal("TEST_DEPLOYED_JOURNAL_PKI is required")
	}
	for _, test := range []struct {
		name, writer, serverName string
		want                     codes.Code
		noCertificate            bool
	}{
		{"authorized writer reaches record validation", "envoy", "journal.noa.local", codes.InvalidArgument, false},
		{"trusted unauthorized SAN is denied", "unauthorized", "journal.noa.local", codes.PermissionDenied, false},
		{"wrong server SAN cannot connect", "envoy", "wrong.noa.local", codes.Unavailable, false},
		{"missing writer certificate cannot connect", "envoy", "journal.noa.local", codes.Unavailable, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			config, err := clientTLSConfig(filepath.Join(directory, "ca.crt"), filepath.Join(directory, test.writer, "tls.crt"), filepath.Join(directory, test.writer, "tls.key"), test.serverName)
			if err != nil {
				t.Fatal(err)
			}
			if test.noCertificate {
				config.Certificates = nil
			}
			conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(config)))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err = api.NewAuditServiceClient(conn).AppendAuditRecord(ctx, &api.AppendAuditRecordRequest{})
			if status.Code(err) != test.want {
				t.Fatalf("code = %s, want %s", status.Code(err), test.want)
			}
			if test.want == codes.Unavailable && !strings.Contains(err.Error(), "tls:") {
				t.Fatal("negative TLS probe failed without an explicit TLS error")
			}
			if test.want == codes.InvalidArgument {
				connection, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", address, config)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("verified server certificate SHA256=%x", sha256.Sum256(connection.ConnectionState().PeerCertificates[0].Raw))
				_ = connection.Close()
			}
		})
	}
}

func TestAuditJournalMTLSTransportAndAuthorization(t *testing.T) {
	trustedCA := newTestCA(t, "trusted journal CA")
	server := trustedCA.issue(t, certificateRequest{commonName: journalTestServerName, dnsNames: []string{journalTestServerName}, usages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	authorized := trustedCA.issue(t, certificateRequest{commonName: "authorized writer", identity: "spiffe://ioc-proxy/sidecar/envoy", usages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	unauthorized := trustedCA.issue(t, certificateRequest{commonName: "other writer", identity: "spiffe://ioc-proxy/sidecar/other", usages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	rogueCA := newTestCA(t, "rogue CA")
	rogue := rogueCA.issue(t, certificateRequest{commonName: "rogue writer", identity: "spiffe://ioc-proxy/sidecar/envoy", usages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})

	address := startJournalTestServer(t, trustedCA.files.ca, server, []string{"spiffe://ioc-proxy/sidecar/envoy"})

	t.Run("authorized workload appends", func(t *testing.T) {
		conn := dialJournalTestClient(t, address, trustedCA.files, authorized)
		defer conn.Close()
		if _, err := api.NewAuditServiceClient(conn).AppendAuditRecord(context.Background(), &api.AppendAuditRecordRequest{}); err != nil {
			t.Fatalf("AppendAuditRecord: %v", err)
		}
	})

	t.Run("trusted but unauthorized workload is denied", func(t *testing.T) {
		conn := dialJournalTestClient(t, address, trustedCA.files, unauthorized)
		defer conn.Close()
		_, err := api.NewAuditServiceClient(conn).AppendAuditRecord(context.Background(), &api.AppendAuditRecordRequest{})
		if status.Code(err) != codes.PermissionDenied {
			t.Fatalf("code = %s, want %s; err=%v", status.Code(err), codes.PermissionDenied, err)
		}
	})

	t.Run("missing client certificate cannot connect", func(t *testing.T) {
		creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: trustedCA.pool, ServerName: journalTestServerName})
		assertJournalDialFails(t, address, creds)
	})

	t.Run("certificate from an untrusted CA cannot connect", func(t *testing.T) {
		creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: trustedCA.pool, Certificates: []tls.Certificate{rogue.tls}, ServerName: journalTestServerName})
		assertJournalDialFails(t, address, creds)
	})
}

type journalTestServer struct {
	api.UnimplementedAuditServiceServer
}

func (journalTestServer) AppendAuditRecord(context.Context, *api.AppendAuditRecordRequest) (*api.AppendAuditRecordResponse, error) {
	return &api.AppendAuditRecordResponse{AuditRecordId: "accepted"}, nil
}

func startJournalTestServer(t *testing.T, caFile string, server testCertificate, identities []string) string {
	t.Helper()
	serverCreds, err := ServerCredentials(caFile, server.files.cert, server.files.key)
	if err != nil {
		t.Fatalf("ServerCredentials: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	grpcServer := grpc.NewServer(grpc.Creds(serverCreds), grpc.ChainUnaryInterceptor(AuditServiceInterceptor(identities)))
	api.RegisterAuditServiceServer(grpcServer, journalTestServer{})
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(func() {
		grpcServer.Stop()
		_ = listener.Close()
	})
	return listener.Addr().String()
}

func dialJournalTestClient(t *testing.T, address string, ca certificateFiles, client testCertificate) *grpc.ClientConn {
	t.Helper()
	creds, err := ClientCredentials(ca.ca, client.files.cert, client.files.key, journalTestServerName)
	if err != nil {
		t.Fatalf("ClientCredentials: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := grpc.DialContext(ctx, address, grpc.WithTransportCredentials(creds), grpc.WithBlock()) //nolint:staticcheck
	if err != nil {
		t.Fatalf("DialContext: %v", err)
	}
	return conn
}

func assertJournalDialFails(t *testing.T, address string, creds credentials.TransportCredentials) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := grpc.DialContext(ctx, address, grpc.WithTransportCredentials(creds), grpc.WithBlock()) //nolint:staticcheck
	if conn != nil {
		defer conn.Close()
	}
	if err == nil {
		t.Fatal("DialContext succeeded, want TLS client authentication failure")
	}
}

type certificateFiles struct{ ca, cert, key string }
type testCertificate struct {
	tls   tls.Certificate
	files certificateFiles
}
type testCA struct {
	certificate *x509.Certificate
	key         crypto.Signer
	pool        *x509.CertPool
	files       certificateFiles
}
type certificateRequest struct {
	commonName string
	dnsNames   []string
	identity   string
	usages     []x509.ExtKeyUsage
}

func newTestCA(t *testing.T, commonName string) testCA {
	t.Helper()
	key := newTestKey(t)
	serial := newTestSerial(t)
	now := time.Now()
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: commonName}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.pem")
	writePEM(t, caFile, "CERTIFICATE", der)
	pool := x509.NewCertPool()
	pool.AddCert(certificate)
	return testCA{certificate: certificate, key: key, pool: pool, files: certificateFiles{ca: caFile}}
}

func (ca testCA) issue(t *testing.T, request certificateRequest) testCertificate {
	t.Helper()
	key := newTestKey(t)
	now := time.Now()
	template := &x509.Certificate{SerialNumber: newTestSerial(t), Subject: pkix.Name{CommonName: request.commonName}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), DNSNames: request.dnsNames, ExtKeyUsage: request.usages, KeyUsage: x509.KeyUsageDigitalSignature}
	if request.identity != "" {
		identity, err := url.Parse(request.identity)
		if err != nil {
			t.Fatal(err)
		}
		template.URIs = []*url.URL{identity}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.certificate, key.Public(), ca.key)
	if err != nil {
		t.Fatal(err)
	}
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyBytes, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyBytes})
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, certificatePEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	tlsCertificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	return testCertificate{tls: tlsCertificate, files: certificateFiles{cert: certFile, key: keyFile}}
}

func newTestKey(t *testing.T) crypto.Signer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func newTestSerial(t *testing.T) *big.Int {
	t.Helper()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	return serial
}

func writePEM(t *testing.T, path, kind string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}
