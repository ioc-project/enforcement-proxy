// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	materialapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func materializeFixture(t *testing.T) (planmodel.HTTPPlan, planmodel.EnvoyOptions) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	plan, err := planmodel.BuildHTTPPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	return plan, opts
}

func readMaterialized(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func materializedCertificate(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(readMaterialized(t, path))
	if block == nil {
		t.Fatal("certificate is not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestMaterializePublishesExactArtifactsAndUsableScopedTLS(t *testing.T) {
	plan, opts := materializeFixture(t)
	got, err := materialapi.MaterializeHTTPPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(opts.OutputDirectory, "generations", plan.Generation)
	if got.OverridePath != filepath.Join(base, "compose.override.json") {
		t.Fatal("wrong override path")
	}
	for name, want := range map[string][]byte{"compose.override.json": plan.ComposeOverride, "envoy/envoy.yaml": plan.EnvoyConfig, "envoy/sidecar-spec.yaml": plan.SidecarConfig} {
		if !bytes.Equal(readMaterialized(t, filepath.Join(base, name)), want) {
			t.Fatalf("artifact changed: %s", name)
		}
	}
	ca := materializedCertificate(t, filepath.Join(base, "envoy", "ca.crt"))
	if !ca.IsCA || !ca.BasicConstraintsValid || ca.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Fatal("invalid installation CA")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	serverDir := filepath.Join(base, "envoy")
	server, err := tls.LoadX509KeyPair(filepath.Join(serverDir, "server.crt"), filepath.Join(serverDir, "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	serverLeaf, err := x509.ParseCertificate(server.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := serverLeaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: opts.GatewayHost, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		t.Fatal(err)
	}
	if _, err := serverLeaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
		t.Fatal("server certificate also authenticates workloads")
	}
	minimum := serverLeaf.NotAfter
	for service, san := range plan.SourceSANs {
		dir := filepath.Join(base, "workloads", service)
		client, err := tls.LoadX509KeyPair(filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key"))
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(client.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		if len(leaf.URIs) != 1 || leaf.URIs[0].String() != san || len(leaf.DNSNames) != 0 || leaf.IsCA {
			t.Fatal("client identity is not exact")
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
			t.Fatal(err)
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
			t.Fatal("client certificate permits server authentication")
		}
		if leaf.NotAfter.Before(minimum) {
			minimum = leaf.NotAfter
		}
		if leaf.NotAfter.After(time.Now().Add(24*time.Hour)) || leaf.NotAfter.After(ca.NotAfter) {
			t.Fatal("leaf lifetime exceeds bounds")
		}
		if !bytes.Equal(readMaterialized(t, filepath.Join(dir, "ca.crt")), readMaterialized(t, filepath.Join(serverDir, "ca.crt"))) {
			t.Fatal("workload trust differs")
		}
		tlsHandshake(t, roots, server, client, opts.GatewayHost, san)
		assertMaterializedMode(t, dir, 0755)
		assertMaterializedMode(t, filepath.Join(dir, "client.key"), 0644)
		if _, err := os.Stat(filepath.Join(dir, "ca.key")); !os.IsNotExist(err) {
			t.Fatal("CA key exposed to workload")
		}
	}
	if !got.ExpiresAt.Equal(minimum) {
		t.Fatal("materialization did not return earliest leaf expiry")
	}
	assertMaterializedMode(t, opts.OutputDirectory, 0700)
	assertMaterializedMode(t, filepath.Join(opts.OutputDirectory, "pki"), 0700)
	assertMaterializedMode(t, filepath.Join(opts.OutputDirectory, "pki", "ca.key"), 0600)
	assertMaterializedMode(t, serverDir, 0755)
	assertMaterializedMode(t, filepath.Join(serverDir, "server.key"), 0644)
	manifest := readMaterialized(t, filepath.Join(base, "manifest.json"))
	if !json.Valid(manifest) || strings.Contains(string(manifest), "PRIVATE KEY") {
		t.Fatal("manifest contains secret or invalid data")
	}
}

func tlsHandshake(t *testing.T, roots *x509.CertPool, server, client tls.Certificate, host, san string) {
	t.Helper()
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	left.SetDeadline(time.Now().Add(time.Second))
	right.SetDeadline(time.Now().Add(time.Second))
	s := tls.Server(left, &tls.Config{Certificates: []tls.Certificate{server}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS13})
	c := tls.Client(right, &tls.Config{Certificates: []tls.Certificate{client}, RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS13})
	done := make(chan error, 1)
	go func() { done <- s.Handshake() }()
	if err := c.Handshake(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	peer := s.ConnectionState().PeerCertificates[0]
	if len(peer.URIs) != 1 || peer.URIs[0].String() != san {
		t.Fatal("TLS peer identity differs")
	}
}

func assertMaterializedMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != want {
		t.Fatalf("wrong artifact mode: got %v err=%v", info, err)
	}
}

func TestMaterializeIsImmutableIdempotentAndReusesInstallationCA(t *testing.T) {
	plan, opts := materializeFixture(t)
	first, err := materialapi.MaterializeHTTPPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotMaterialized(t, opts.OutputDirectory)
	second, err := materialapi.MaterializeHTTPPlan(plan, opts)
	if err != nil || first != second {
		t.Fatalf("materialization changed expiry or path: %v", err)
	}
	if !reflect.DeepEqual(before, snapshotMaterialized(t, opts.OutputDirectory)) {
		t.Fatal("existing generation was modified")
	}
	plan.Generation = "another-generation"
	if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
	after := snapshotMaterialized(t, opts.OutputDirectory)
	for _, file := range []string{"pki/ca.crt", "pki/ca.key"} {
		if !bytes.Equal(before[file], after[file]) {
			t.Fatal("CA was reissued")
		}
	}
}

func snapshotMaterialized(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[rel] = readMaterialized(t, path)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestMaterializeRejectsCorruptionWithoutOverwritingPublishedGeneration(t *testing.T) {
	for _, artifact := range []string{"envoy/envoy.yaml", "envoy/server.key", "workloads/coordinator/client.crt", "manifest.json", "unexpected"} {
		t.Run(artifact, func(t *testing.T) {
			plan, opts := materializeFixture(t)
			if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err != nil {
				t.Fatal(err)
			}
			base := filepath.Join(opts.OutputDirectory, "generations", plan.Generation)
			if err := os.WriteFile(filepath.Join(base, artifact), []byte("corrupted"), 0644); err != nil {
				t.Fatal(err)
			}
			before := snapshotMaterialized(t, opts.OutputDirectory)
			if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err == nil {
				t.Fatal("corrupted generation accepted")
			}
			if !reflect.DeepEqual(before, snapshotMaterialized(t, opts.OutputDirectory)) {
				t.Fatal("integrity failure modified existing state")
			}
		})
	}
}

func TestMaterializeRejectsChangedIdentityForExistingGeneration(t *testing.T) {
	for _, field := range []string{"san", "gateway", "epoch", "config"} {
		t.Run(field, func(t *testing.T) {
			plan, opts := materializeFixture(t)
			if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err != nil {
				t.Fatal(err)
			}
			switch field {
			case "san":
				plan.SourceSANs["worker"] = "spiffe://ioc.local/other"
			case "gateway":
				opts.GatewayHost = "other"
			case "epoch":
				opts.Epoch = "other"
			case "config":
				plan.EnvoyConfig = []byte("changed")
			}
			if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err == nil {
				t.Fatal("changed generation identity accepted")
			}
		})
	}
}

func TestMaterializeRejectsTraversalSymlinksAndIncompletePublication(t *testing.T) {
	for _, attack := range []string{"generation traversal", "service traversal", "root symlink", "pki symlink", "generations symlink", "generation symlink", "incomplete generation", "invalid san"} {
		t.Run(attack, func(t *testing.T) {
			plan, opts := materializeFixture(t)
			outside := t.TempDir()
			sentinel := filepath.Join(outside, "sentinel")
			if err := os.WriteFile(sentinel, []byte("unchanged"), 0600); err != nil {
				t.Fatal(err)
			}
			switch attack {
			case "generation traversal":
				plan.Generation = "../outside"
			case "service traversal":
				plan.SourceSANs["../../outside"] = "spiffe://ioc.local/other"
			case "root symlink":
				os.Remove(opts.OutputDirectory)
				if err := os.Symlink(outside, opts.OutputDirectory); err != nil {
					t.Fatal(err)
				}
			case "pki symlink":
				if err := os.Symlink(outside, filepath.Join(opts.OutputDirectory, "pki")); err != nil {
					t.Fatal(err)
				}
			case "generations symlink":
				if err := os.Symlink(outside, filepath.Join(opts.OutputDirectory, "generations")); err != nil {
					t.Fatal(err)
				}
			case "generation symlink":
				os.Mkdir(filepath.Join(opts.OutputDirectory, "generations"), 0700)
				if err := os.Symlink(outside, filepath.Join(opts.OutputDirectory, "generations", plan.Generation)); err != nil {
					t.Fatal(err)
				}
			case "incomplete generation":
				if err := os.MkdirAll(filepath.Join(opts.OutputDirectory, "generations", plan.Generation), 0700); err != nil {
					t.Fatal(err)
				}
			case "invalid san":
				plan.SourceSANs["worker"] = "not a URI"
			}
			if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err == nil {
				t.Fatal("unsafe or incomplete publication accepted")
			}
			if string(readMaterialized(t, sentinel)) != "unchanged" {
				t.Fatal("write escaped selected root")
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 1 {
				t.Fatal("publication escaped root")
			}
		})
	}
}

func TestMaterializeModesDoNotDependOnControllerUmask(t *testing.T) {
	previous := syscall.Umask(0077)
	defer syscall.Umask(previous)
	plan, opts := materializeFixture(t)
	result, err := materialapi.MaterializeHTTPPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(result.OverridePath)
	assertMaterializedMode(t, filepath.Join(base, "envoy"), 0755)
	assertMaterializedMode(t, filepath.Join(base, "envoy", "server.key"), 0644)
	assertMaterializedMode(t, filepath.Join(base, "workloads", "worker"), 0755)
	assertMaterializedMode(t, filepath.Join(base, "workloads", "worker", "client.key"), 0644)
	if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
}

func TestMaterializeLeafExpiryIsBoundedByExistingCA(t *testing.T) {
	plan, opts := materializeFixture(t)
	if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
	caDir := filepath.Join(opts.OutputDirectory, "pki")
	ca := materializedCertificate(t, filepath.Join(caDir, "ca.crt"))
	keyBlock, _ := pem.Decode(readMaterialized(t, filepath.Join(caDir, "ca.key")))
	key, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	ca.NotAfter = time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, ca.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caDir, "ca.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		t.Fatal(err)
	}
	plan.Generation = "bounded-ca-generation"
	got, err := materialapi.MaterializeHTTPPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ExpiresAt.Equal(ca.NotAfter) {
		t.Fatal("leaf exceeded CA validity")
	}
}

func TestMaterializeFailureDoesNotPublishPartialGeneration(t *testing.T) {
	plan, opts := materializeFixture(t)
	if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
	// A valid pre-existing CA may impose constraints that exclude this gateway.
	// The new leaves must be verified before publishing the staged generation.
	caDir := filepath.Join(opts.OutputDirectory, "pki")
	ca := materializedCertificate(t, filepath.Join(caDir, "ca.crt"))
	keyBlock, _ := pem.Decode(readMaterialized(t, filepath.Join(caDir, "ca.key")))
	key, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	ca.PermittedDNSDomainsCritical = true
	ca.PermittedDNSDomains = []string{"other.example"}
	ca.Extensions = nil
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, ca.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caDir, "ca.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		t.Fatal(err)
	}
	plan.Generation = "constrained-generation"
	if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err == nil {
		t.Fatal("unusable certificate identity published")
	}
	entries, err := os.ReadDir(filepath.Join(opts.OutputDirectory, "generations"))
	if err != nil || len(entries) != 1 || entries[0].Name() == plan.Generation {
		t.Fatal("failed generation left partial publication or staging files")
	}
}

func TestMaterializeVerifiesCryptographicIdentityBeyondManifestHashes(t *testing.T) {
	for _, mutation := range []string{"wrong identity", "mismatched key", "expiry extended"} {
		t.Run(mutation, func(t *testing.T) {
			plan, opts := materializeFixture(t)
			result, err := materialapi.MaterializeHTTPPlan(plan, opts)
			if err != nil {
				t.Fatal(err)
			}
			base := filepath.Dir(result.OverridePath)
			var manifest map[string]any
			if err := json.Unmarshal(readMaterialized(t, filepath.Join(base, "manifest.json")), &manifest); err != nil {
				t.Fatal(err)
			}
			if mutation == "expiry extended" {
				manifest["expires_at"] = result.ExpiresAt.Add(time.Hour).Format(time.RFC3339Nano)
			} else {
				for _, file := range []string{"client.crt", "client.key"} {
					if mutation == "mismatched key" && file == "client.crt" {
						continue
					}
					raw := readMaterialized(t, filepath.Join(base, "workloads", "worker", file))
					name := "workloads/coordinator/" + file
					if err := os.WriteFile(filepath.Join(base, name), raw, 0644); err != nil {
						t.Fatal(err)
					}
					sum := sha256.Sum256(raw)
					manifest["files"].(map[string]any)[name] = fmt.Sprintf("%x", sum)
				}
			}
			raw, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(base, "manifest.json"), raw, 0644); err != nil {
				t.Fatal(err)
			}
			if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err == nil {
				t.Fatal("incoherent certificate identity accepted")
			}
		})
	}
}

func TestMaterializeDoesNotCreateAncestorsOutsideSelectedRoot(t *testing.T) {
	plan, opts := materializeFixture(t)
	ancestor := filepath.Join(opts.OutputDirectory, "unselected-parent")
	opts.OutputDirectory = filepath.Join(ancestor, "selected-root")
	if _, err := materialapi.MaterializeHTTPPlan(plan, opts); err == nil {
		t.Fatal("created an unselected ancestor")
	}
	if _, err := os.Stat(ancestor); !os.IsNotExist(err) {
		t.Fatal("wrote outside selected output root")
	}
}
