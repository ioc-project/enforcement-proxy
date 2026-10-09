package hostipc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnvoyUsesMTLSAndPreservesActivityBytes(t *testing.T) {
	const carrier = "00-11111111111111111111111111111111-2222222222222222-01"
	const body = `{"metadata":{"observe":{"traceparent":"00-11111111111111111111111111111111-2222222222222222-01"}},"parts":[{"text":"Porto amanhã"}]}`
	creds, certificate, ca := testCredentials(t)
	for _, test := range []struct {
		status      int
		reply, code string
	}{
		{200, `{"response":"completed"}`, ""},
		{403, "blocked by enforcement\n", "blocked"},
		{403, "blocked: enforcement unavailable\n", "authorization_unavailable"},
		{403, "blocked: invalid enforcement input or peer binding\n", "authorization_unavailable"},
		{503, "unavailable", "authorization_unavailable"},
		{502, "NOA upstream failed\n", "upstream_error"},
		{200, `{"result":"not the response contract"}`, "transport_error"},
		{200, strings.Repeat("x", 1024*1024+1), "transport_error"},
		{302, "redirect", "authorization_unavailable"},
	} {
		name := test.reply
		if len(name) > 80 {
			name = "oversized response"
		}
		t.Run(name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
					t.Error("missing verified client")
				}
				raw, _ := io.ReadAll(r.Body)
				if string(raw) != body || r.Header.Get("traceparent") != carrier || r.URL.Path != "/planner" {
					t.Errorf("changed held activity: %s", raw)
				}
				if test.status == 302 {
					w.Header().Set("Location", "/bypass")
				}
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.reply))
			}))
			server.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: ca, MinVersion: tls.VersionTLS12}
			server.StartTLS()
			defer server.Close()
			answer, err := SendHTTP(context.Background(), server.URL+"/planner", creds, body, carrier)
			if test.code == "" {
				if err != nil || answer != "completed" {
					t.Fatalf("%q %v", answer, err)
				}
				return
			}
			var failure *DispatchError
			if !errors.As(err, &failure) || failure.Code != test.code {
				t.Fatalf("error=%v, want %s", err, test.code)
			}
		})
	}
}
func TestEnvoyRejectsInvalidActivityBeforeDial(t *testing.T) {
	for _, body := range []string{`{}`, `{"metadata":{"observe":{"traceparent":"wrong"}}}`, strings.Repeat("x", 65537)} {
		if _, err := SendHTTP(context.Background(), "https://invalid.example/", t.TempDir(), body, "00-11111111111111111111111111111111-2222222222222222-01"); err == nil || !strings.Contains(err.Error(), "activity") {
			t.Fatalf("activity not rejected before credential access: %v", err)
		}
	}
}

func TestEnvoyRejectsInvalidTraceFlagsBeforeCredentialAccess(t *testing.T) {
	carrier := "00-11111111111111111111111111111111-2222222222222222-xx"
	body := `{"metadata":{"observe":{"traceparent":"` + carrier + `"}}}`
	if err := ValidateHTTPActivity([]byte(body), carrier); err == nil {
		t.Fatal("non-hex trace flags accepted")
	}
}

func testCredentials(t *testing.T) (string, tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "demo test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: private})
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	for name, content := range map[string][]byte{"ca.crt": certPEM, "client.crt": certPEM, "client.key": keyPEM} {
		if err := os.WriteFile(filepath.Join(directory, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ca := x509.NewCertPool()
	ca.AppendCertsFromPEM(certPEM)
	return directory, certificate, ca
}
