// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	cfenforcement "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"math/big"

	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cfTLSFixture(t *testing.T) (map[string]string, tls.Certificate, *x509.CertPool) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"cfn.test"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, certificate, certificate, public, key)
	if err != nil {
		t.Fatal(err)
	}
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	if err = os.WriteFile(certFile, certificatePEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(keyFile, keyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	leaf, err := tls.X509KeyPair(certificatePEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certificatePEM)
	return map[string]string{"CF_ENFORCEMENT_TLS_CA_FILE": certFile, "CF_ENFORCEMENT_TLS_CERT_FILE": certFile, "CF_ENFORCEMENT_TLS_KEY_FILE": keyFile, "CF_ENFORCEMENT_TLS_SERVER_NAME": "cfn.test"}, leaf, roots
}

func TestCFEnvironmentTLSRejectsIncompleteAndConflictingCredentials(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"certificate without key": {"CF_ENFORCEMENT_TLS_CERT_FILE": "cert.pem"},
		"key without certificate": {"CF_ENFORCEMENT_TLS_KEY_FILE": "key.pem"},
		"plaintext with TLS":      {"CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true", "CF_ENFORCEMENT_TLS_SERVER_NAME": "cfn.test"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := cfenforcement.ConfigFromEnv(func(k string) string { return env[k] }); err == nil {
				t.Fatal("invalid CF TLS configuration accepted")
			}
		})
	}
}

func TestCFEnvironmentDefersOwnerTLSFileAccessUntilDial(t *testing.T) {
	env := map[string]string{"CF_ENFORCEMENT_ADDRESS": "cfn.invalid:443", "CF_ENFORCEMENT_TLS_CA_FILE": "/nonexistent/cfn-ca.pem"}
	cfg, err := cfenforcement.ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("controller tried to read workload TLS files: %v", err)
	}
	if _, err = cfenforcement.Dial(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "CF_ENFORCEMENT_TLS_CA_FILE") {
		t.Fatalf("dial did not resolve owner CA: %v", err)
	}
}
