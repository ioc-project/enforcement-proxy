// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"google.golang.org/grpc"
)

type bindingCF struct {
	cfpb.UnimplementedEnforcementServer
	calls atomic.Int32
}

func (s *bindingCF) GetDisposition(_ context.Context, in *cfpb.GetDispositionRequest) (*cfpb.GetDispositionResponse, error) {
	s.calls.Add(1)
	if in.GetPayload().GetSourceAgentId() != "source" || in.GetPayload().GetDestinationAgentId() != "destination" {
		return nil, fmt.Errorf("unexpected decision subjects")
	}
	return &cfpb.GetDispositionResponse{Action: cfpb.GetDispositionResponse_ACTION_ALLOW}, nil
}

// peerCommandOutput is shared by the Docker fixture and its subprocess regression tests.
func peerCommandOutput(ctx context.Context, program string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func TestPeerCommandOutputSeparatesDiagnostics(t *testing.T) {
	out, err := peerCommandOutput(context.Background(), "sh", "-c", "printf 'container-id\\n'; printf 'Unable to find image locally; pulling\\n' >&2")
	if err != nil || out != "container-id" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestPeerCommandOutputRetainsFailureDiagnostics(t *testing.T) {
	_, err := peerCommandOutput(context.Background(), "sh", "-c", "printf 'mount failed' >&2; exit 1")
	if err == nil || !strings.Contains(err.Error(), "mount failed") {
		t.Fatalf("missing stderr: %v", err)
	}
}

// This isolated ABI test owns its explicit admission state. It exercises the
// production gate, including revocation, instead of bypassing controller fencing.
func peerActivationLease(t *testing.T, dir string) func(bool) {
	t.Helper()
	var mu sync.Mutex
	state := runtimegate.State{Epoch: "peer-test-epoch", Generation: "peer-test-generation"}
	publish := func(revoked *bool) {
		mu.Lock()
		defer mu.Unlock()
		if revoked != nil {
			state.Revoked = *revoked
		}
		state.Revision++
		state.ExpiresAt = time.Now().UTC().Add(15 * time.Second)
		body, err := json.Marshal(state)
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "activation.pending"), body, 0644)
		}
		if err == nil {
			err = os.Rename(filepath.Join(dir, "activation.pending"), filepath.Join(dir, "activation.json"))
		}
		if err != nil {
			t.Errorf("publish test admission: %v", err)
		}
	}
	publish(nil)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				publish(nil)
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-done })
	return func(revoked bool) { publish(&revoked) }
}

func peerBootstrap(t *testing.T, spec []byte, port int) []byte {
	t.Helper()
	config, err := os.ReadFile("testdata/peer-binding-envoy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	config = []byte(strings.ReplaceAll(string(config), "__UPSTREAM_PORT__", fmt.Sprint(port)))
	return []byte(strings.ReplaceAll(string(config), "__SPEC_SHA256__", fmt.Sprintf("%x", sha256.Sum256(spec))))
}

func TestPeerBootstrapRequiresActivation(t *testing.T) {
	spec := []byte(`{"mediation":{"inbound":{"routes":[]}}}`)
	config := peerBootstrap(t, spec, 8080)
	_, reference, ok := strings.Cut(string(config), "value: '")
	if !ok {
		t.Fatal("missing fixture plugin reference")
	}
	reference, _, _ = strings.Cut(reference, "'")
	plugin, err := envoy.ParsePluginReference([]byte(reference))
	if err != nil {
		t.Fatal(err)
	}
	if plugin.SpecSHA256 != fmt.Sprintf("%x", sha256.Sum256(spec)) || plugin.ActivationFile != "/test/activation.json" {
		t.Fatal("fixture must bind exact spec and mounted admission state")
	}
	dir := t.TempDir()
	revoke := peerActivationLease(t, dir)
	plugin.ActivationFile = filepath.Join(dir, "activation.json")
	gate, err := activationGate(plugin)
	if err != nil || gate.Check() != nil {
		t.Fatalf("fixture admission unavailable: %v", err)
	}
	revoke(true)
	if gate.Check() == nil {
		t.Fatal("fixture cannot override production revocation")
	}
}

// Opt-in real Envoy ABI/TLS/routing test. CF is an in-process fixture; this is
// not production CF/CE or durable journal acceptance. Build the installer image
// first and set ENVOY_PEER_BINDING_IMAGE to its tag. Docker Desktop is supported;
// Linux Docker uses the explicit host-gateway mapping below.
func TestEnvoyPeerBindingIntegration(t *testing.T) {
	installer := os.Getenv("ENVOY_PEER_BINDING_IMAGE")
	pluginArtifact := os.Getenv("ENVOY_PEER_BINDING_PLUGIN")
	if installer == "" && pluginArtifact == "" {
		t.Skip("set ENVOY_PEER_BINDING_IMAGE or ENVOY_PEER_BINDING_PLUGIN to a current Linux plugin artifact")
	}
	dir := t.TempDir()
	command := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		out, err := peerCommandOutput(ctx, "docker", args...)
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", args[0], err, out)
		}
		return out
	}
	// Register stable names before Docker can create resources. Pull diagnostics
	// and partial startup failures must not break lookup or cleanup.
	var token [8]byte
	if _, err := rand.Read(token[:]); err != nil {
		t.Fatal(err)
	}
	if pluginArtifact != "" {
		plugin, err := os.ReadFile(pluginArtifact)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.so"), plugin, 0644); err != nil {
			t.Fatal(err)
		}
	} else {
		id := fmt.Sprintf("ioc-binding-installer-%x", token)
		t.Cleanup(func() { exec.Command("docker", "rm", "-f", id).Run() })
		command("create", "--name", id, installer)
		command("cp", id+":/ioc_sidecar_core.so", filepath.Join(dir, "plugin.so"))
	}
	write := func(name string, value any) {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), body, 0644); err != nil {
			t.Fatal(err)
		}
	}
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "binding test CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), caPEM, 0644); err != nil {
		t.Fatal(err)
	}
	cert := func(name, identity string, serial int64) tls.Certificate {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{"localhost"}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
		if identity != "" {
			uri, _ := url.Parse(identity)
			template.URIs = []*url.URL{uri}
		}
		der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		keyDER, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		certPEM, keyPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
		for suffix, data := range map[string][]byte{".pem": certPEM, ".key": keyPEM} {
			if err := os.WriteFile(filepath.Join(dir, name+suffix), data, 0644); err != nil {
				t.Fatal(err)
			}
		}
		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			t.Fatal(err)
		}
		return pair
	}
	cert("server", "", 2)
	good, wrong := cert("client", "spiffe://test/source", 3), cert("wrong", "spiffe://test/other", 4)
	listen := func() net.Listener {
		t.Helper()
		l, err := net.Listen("tcp", "0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		return l
	}
	cfListener, upstreamListener := listen(), listen()
	cfServer, fixture := grpc.NewServer(), &bindingCF{}
	cfpb.RegisterEnforcementServer(cfServer, fixture)
	go cfServer.Serve(cfListener)
	t.Cleanup(cfServer.Stop)
	var upstreamCalls atomic.Int32
	upstream := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { upstreamCalls.Add(1); w.Write([]byte("allowed")) }), ReadHeaderTimeout: time.Second}
	go upstream.Serve(upstreamListener)
	t.Cleanup(func() { upstream.Close() })
	port := func(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }
	routes := []any{}
	for _, path := range []string{"/ok", "/wrong"} {
		routes = append(routes, map[string]any{"path": path, "mas_id": "mas", "source_agent_id": "source", "destination_agent_id": "destination", "protocol": "http", "item_kind": "tool_call", "operating_model": "black-box", "source_uri_san": "spiffe://test/source", "upstream_cluster": "upstream"})
	}
	write("spec.json", map[string]any{"mediation": map[string]any{"inbound": map[string]any{"routes": routes}}})
	spec, err := os.ReadFile(filepath.Join(dir, "spec.json"))
	if err != nil {
		t.Fatal(err)
	}
	revoke := peerActivationLease(t, dir)
	config := peerBootstrap(t, spec, port(upstreamListener))
	if err := os.WriteFile(filepath.Join(dir, "envoy.yaml"), config, 0644); err != nil {
		t.Fatal(err)
	}
	container := fmt.Sprintf("ioc-binding-envoy-%x", token)
	args := []string{"run", "-d", "--name", container, "--add-host", "host.docker.internal:host-gateway", "-p", "127.0.0.1::18080", "-v", dir + ":/test:ro"}
	for _, env := range []string{fmt.Sprintf("CF_ENFORCEMENT_ADDRESS=host.docker.internal:%d", port(cfListener)), "CF_ENFORCEMENT_ALLOW_PLAINTEXT=true", "CF_ENFORCEMENT_TIMEOUT=500ms", fmt.Sprintf("AUDIT_JOURNAL_ADDRESS=host.docker.internal:%d", port(cfListener)), "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL=true", "MAX_MEDIATED_BODY_BYTES=1024", "AUDIT_CAPTURE_MAX_BYTES=1024", "AUDIT_REDACT_PATTERNS=[]", "ENFORCEMENT_FAILURE_POSTURE=fail_open"} {
		args = append(args, "-e", env)
	}
	args = append(args, "envoyproxy/envoy:contrib-v1.38.0", "-c", "/test/envoy.yaml", "--concurrency", "1", "--log-level", "error")
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", container).CombinedOutput()
			t.Log(string(out))
		}
		exec.Command("docker", "rm", "-f", container).Run()
	})
	command(args...)
	endpoint := command("port", container, "18080/tcp")
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(caPEM)
	deadline := time.Now().Add(15 * time.Second)
	for {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", endpoint, &tls.Config{RootCAs: roots, ServerName: "localhost", Certificates: []tls.Certificate{good}, MinVersion: tls.VersionTLS12})
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Envoy did not start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, tc := range []struct {
		name, path string
		certs      []tls.Certificate
		status     int
		calls      int32
		revoked    bool
	}{
		{"missing certificate", "/ok", nil, 403, 0, false},
		{"wrong authenticated source", "/ok", []tls.Certificate{wrong}, 403, 0, false},
		{"wrong routed destination", "/wrong", []tls.Certificate{good}, 403, 0, false},
		{"bound source and destination", "/ok", []tls.Certificate{good}, 200, 1, false},
		{"revoked despite CF fail open", "/ok", []tls.Certificate{good}, 403, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.revoked {
				revoke(true)
			}
			transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "localhost", Certificates: tc.certs, MinVersion: tls.VersionTLS12}}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
			request, _ := http.NewRequest("GET", "https://"+endpoint+tc.path, nil)
			request.Header.Set("x-forwarded-client-cert", "URI=spiffe://test/source")
			beforeCF, beforeUpstream := fixture.calls.Load(), upstreamCalls.Load()
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != tc.status || fixture.calls.Load()-beforeCF != tc.calls || upstreamCalls.Load()-beforeUpstream != tc.calls {
				t.Fatalf("status=%d body=%s CF=%d upstream=%d", response.StatusCode, body, fixture.calls.Load()-beforeCF, upstreamCalls.Load()-beforeUpstream)
			}
		})
	}
}
