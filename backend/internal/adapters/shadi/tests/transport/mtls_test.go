// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package transport_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/tests/internal/testsupport"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/transporttls"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestPrivateHTTPSRequiresTrustedBoundClient(t *testing.T) {
	caPub, caKey, _ := ed25519.GenerateKey(rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, caPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	issue := func(identity string, server bool) ([]byte, []byte) {
		pub, key, _ := ed25519.GenerateKey(rand.Reader)
		serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
		leaf := &x509.Certificate{SerialNumber: serial, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		if server {
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			leaf.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		} else {
			uri, _ := url.Parse(identity)
			leaf.URIs = []*url.URL{uri}
		}
		var der []byte
		var e error
		if identity == "spiffe://test/untrusted-ca" {
			der, e = x509.CreateCertificate(rand.Reader, leaf, leaf, pub, key)
		} else {
			der, e = x509.CreateCertificate(rand.Reader, leaf, ca, pub, caKey)
		}
		if e != nil {
			t.Fatal(e)
		}
		pk, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			t.Fatal(e)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})
	}
	dir := t.TempDir()
	cert, key := issue("", true)
	for name, data := range map[string][]byte{"ca": caPEM, "cert": cert, "key": key} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	config, err := transporttls.ServerTLSConfig(filepath.Join(dir, "ca"), filepath.Join(dir, "cert"), filepath.Join(dir, "key"))
	if err != nil {
		t.Fatal(err)
	}
	h, _ := support.NewHandler(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	server := httptest.NewUnstartedServer(h)
	server.TLS = config
	server.StartTLS()
	defer server.Close()
	for _, tc := range []struct {
		name, identity string
		expect         int
	}{{"missing", "", 0}, {"untrusted CA", "spiffe://test/untrusted-ca", 0}, {"unregistered", "spiffe://test/outsider", 403}, {"wrong host", "spiffe://test/receiver", 403}, {"allowed", "spiffe://test/sender", 200}} {
		t.Run(tc.name, func(t *testing.T) {
			clientTLS := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool}
			if tc.identity != "" {
				c, k := issue(tc.identity, false)
				pair, e := tls.X509KeyPair(c, k)
				if e != nil {
					t.Fatal(e)
				}
				clientTLS.Certificates = []tls.Certificate{pair}
				clientTLS.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &pair, nil }
			}
			transport := &http.Transport{TLSClientConfig: clientTLS}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: time.Second}
			payload, _ := json.Marshal(support.Request())
			response, e := client.Post(server.URL+"/evaluate", "application/json", bytes.NewReader(payload))
			if tc.expect == 0 {
				if e == nil {
					response.Body.Close()
					t.Fatal("unauthenticated TLS handshake accepted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			response.Body.Close()
			if response.StatusCode != tc.expect {
				t.Fatalf("status=%d", response.StatusCode)
			}
		})
	}
}
