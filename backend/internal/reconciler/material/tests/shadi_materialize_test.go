// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	shadiverifier "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	materialapi "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	identitymaterial "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material/identity"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func TestSHADiImmutableMaterialAndRealTLS(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	p, err := planmodel.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	// This adapter stub isolates the installed Rust identity command. The
	// production path always executes the pinned ioc-shadi-identity helper.
	// Use actual valid Ed25519 did:key fixtures, never workload aliases as DIDs.
	binary := filepath.Join(t.TempDir(), "identity-helper")
	script := "#!/bin/sh\ncase \"$2\" in\n"
	for _, service := range contract.SortedNames(p.SHADi.Hosts) {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		did := "did:key:z" + base58Test(append([]byte{0xed, 0x01}, pub...))
		script += service + ") printf '%s' '" + did + "';;\n"
	}
	script += "*) exit 2;;\nesac\n"
	if err = os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	opts.IdentityBinary = binary
	material, err := materialapi.MaterializeSHADiPlan(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := materialapi.MaterializeSHADiPlan(p, opts)
	if err != nil || !repeat.ExpiresAt.Equal(material.ExpiresAt) {
		t.Fatalf("immutable verification failed: %+v %v", repeat, err)
	}
	base := filepath.Join(opts.OutputDirectory, "generations", p.Generation)
	caRaw, err := os.ReadFile(filepath.Join(base, "verifier", "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(caRaw)
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(base, "verifier", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	config, err := shadiverifier.ReadConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if config.Activation == nil || config.Activation.Generation != p.Generation {
		t.Fatal("missing immutable activation fence")
	}
	for _, host := range config.Hosts {
		var service string
		for key, h := range p.SHADi.Hosts {
			if h.Identity.LocalAgent == host.LocalAgent {
				service = key
			}
		}
		certRaw, _ := os.ReadFile(filepath.Join(base, "hosts", service, "client.crt"))
		block, _ := pem.Decode(certRaw)
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !identitymaterial.VerifyCertificate(cert, ca, service, host.CertificateURI) {
			t.Fatal("host credential is not a real scoped mTLS certificate")
		}
	}
	if err = os.WriteFile(filepath.Join(base, "hosts", "planner-host", "host.json"), []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = materialapi.MaterializeSHADiPlan(p, opts); err == nil {
		t.Fatal("changed immutable generation accepted")
	}
}
func base58Test(raw []byte) string {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	n := new(big.Int).SetBytes(raw)
	base := big.NewInt(58)
	var out []byte
	for n.Sign() > 0 {
		q, r := new(big.Int), new(big.Int)
		q.QuoRem(n, base, r)
		out = append(out, alphabet[r.Int64()])
		n = q
	}
	slices.Reverse(out)
	return string(out)
}

func TestSHADiPhysicalCredentialsFencePodReplacement(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	plan, err := planmodel.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	host := plan.SHADi.Hosts["planner-host"]
	caPEM, keyPEM, err := materialapi.NewSHADiSigner(opts.Installation)
	if err != nil {
		t.Fatal(err)
	}
	stable := map[string][]byte{"hosts/planner-host/seed": []byte("stable-seed"), "hosts/planner-host/did": []byte("did:key:stable-logical-fixture"), "hosts/planner-host/host.json": []byte(`{"peers":{}}`)}
	first, firstRegistry, _, err := materialapi.IssueSHADiPhysicalHost(host, stable, opts, caPEM, keyPEM, "pod-first")
	if err != nil {
		t.Fatal(err)
	}
	second, secondRegistry, _, err := materialapi.IssueSHADiPhysicalHost(host, stable, opts, caPEM, keyPEM, "pod-second")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first["client.key"], second["client.key"]) || firstRegistry.CertificateURI == secondRegistry.CertificateURI {
		t.Fatal("replacement reused physical credential")
	}
	if firstRegistry.AgentID != secondRegistry.AgentID || firstRegistry.DID != secondRegistry.DID || !bytes.Equal(first["seed"], second["seed"]) {
		t.Fatal("physical replacement changed logical identity")
	}
	block, _ := pem.Decode(caPEM)
	ca, _ := x509.ParseCertificate(block.Bytes)
	block, _ = pem.Decode(first["client.crt"])
	cert, _ := x509.ParseCertificate(block.Bytes)
	if !identitymaterial.VerifyCertificate(cert, ca, "planner-host", firstRegistry.CertificateURI) || identitymaterial.VerifyCertificate(cert, ca, "planner-host", secondRegistry.CertificateURI) {
		t.Fatal("physical SAN is not fenced")
	}
}

func TestSHADiMaterializerWithInstalledIdentityImplementation(t *testing.T) {
	binary := os.Getenv("SHADI_IDENTITY_BINARY")
	if binary == "" {
		t.Skip("set SHADI_IDENTITY_BINARY to the built pinned identity CLI for cryptographic identity integration")
	}
	ids, model, opts := shadiFixture(t)
	opts.IdentityBinary = binary
	plan, err := planmodel.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	material, err := materialapi.MaterializeSHADiPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = materialapi.MaterializeSHADiPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(material.OverridePath)
	raw, err := os.ReadFile(filepath.Join(base, "verifier/config.json"))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := shadiverifier.ReadConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range registry.Hosts {
		if !strings.HasPrefix(host.DID, "did:key:z") || len(host.DID) < 40 {
			t.Fatal("identity implementation did not emit a real did:key")
		}
		var service string
		for key, value := range plan.SHADi.Hosts {
			if value.Identity.LocalAgent == host.LocalAgent {
				service = key
			}
		}
		seed, err := os.ReadFile(filepath.Join(base, "hosts", service, "seed"))
		if err != nil {
			t.Fatal(err)
		}
		did, err := identitymaterial.DID(binary, host.LocalAgent, string(seed))
		if err != nil || did != host.DID {
			t.Fatal("issued DID does not match persisted SHADi seed")
		}
	}
}

func TestSHADiReplicaGroupUsesSharedRealDIDAndDistinctPhysicalTLS(t *testing.T) {
	binary := os.Getenv("SHADI_IDENTITY_BINARY")
	if binary == "" {
		t.Skip("set SHADI_IDENTITY_BINARY to qualify grouped cryptographic issuance")
	}
	ids, model, opts := shadiFixture(t)
	opts.IdentityBinary = binary
	plan, err := planmodel.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	original := plan.SHADi.Hosts["planner-host"]
	original.LogicalService = "planner-host"
	plan.SHADi.Hosts["planner-host"] = original
	replica := original
	replica.Service = "planner-host-replica"
	replica.Identity.CertificateURI += "/replica/second"
	plan.SHADi.Hosts[replica.Service] = replica
	caPEM, keyPEM, err := materialapi.NewSHADiSigner(opts.Installation)
	if err != nil {
		t.Fatal(err)
	}
	files, _, err := materialapi.IssueSHADiArtifacts(plan, opts, caPEM, keyPEM, &runtimegate.Reference{Path: "/control.json", Epoch: opts.Epoch, Generation: plan.Generation})
	if err != nil {
		t.Fatal(err)
	}
	first, second := "hosts/planner-host/", "hosts/planner-host-replica/"
	if !bytes.Equal(files[first+"seed"], files[second+"seed"]) || !bytes.Equal(files[first+"did"], files[second+"did"]) {
		t.Fatal("explicit replica group changed its shared logical transport identity")
	}
	if bytes.Equal(files[first+"client.key"], files[second+"client.key"]) {
		t.Fatal("replicas reused a physical private key")
	}
	block, _ := pem.Decode(caPEM)
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for prefix, host := range map[string]planmodel.SHADiHost{first: original, second: replica} {
		block, _ := pem.Decode(files[prefix+"client.crt"])
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !identitymaterial.VerifyCertificate(cert, ca, "planner-host", host.Identity.CertificateURI) {
			t.Fatal("replica credential does not bind shared DNS plus its own physical URI")
		}
	}
	registry, err := shadiverifier.ReadConfig(bytes.NewReader(files["verifier/config.json"]))
	if err != nil {
		t.Fatal(err)
	}
	if len(registry.Hosts) != len(plan.SHADi.Hosts) {
		t.Fatal("physical replica missing from trusted registry")
	}
	replica.Identity.AgentID = "another-canonical-id"
	plan.SHADi.Hosts[replica.Service] = replica
	if _, _, err = materialapi.IssueSHADiArtifacts(plan, opts, caPEM, keyPEM, registry.Activation); err == nil {
		t.Fatal("replica group accepted conflicting canonical identity")
	}
}

func TestSHADiMaterializerFailsClosedWithoutIdentityImplementation(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	p, err := planmodel.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.IdentityBinary = filepath.Join(t.TempDir(), "not-installed")
	if _, err = materialapi.MaterializeSHADiPlan(p, opts); err == nil {
		t.Fatal("minted transport identity without the installed SHADi implementation")
	}
	if _, err = os.Stat(filepath.Join(opts.OutputDirectory, "generations", p.Generation)); !os.IsNotExist(err) {
		t.Fatal("failed generation was published")
	}
}

func TestSHADiReplicaStartupArtifactsAreImmutableAndConfined(t *testing.T) {
	binary := os.Getenv("SHADI_IDENTITY_BINARY")
	if binary == "" {
		t.Skip("set SHADI_IDENTITY_BINARY for real issued generation verification")
	}
	ids, model, opts := shadiFixture(t)
	opts.IdentityBinary = binary
	plan, err := planmodel.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	script := []byte("#!/bin/sh\nexec /usr/local/bin/ioc-shadi-host\n")
	plan.Replicas = &planmodel.ReplicaExpansion{Files: map[string][]byte{"startup/planner-host/start.sh": script}}
	material, err := materialapi.MaterializeSHADiPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(material.OverridePath), "startup/planner-host/start.sh")
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, script) {
		t.Fatal("qualified startup artifact was not published in immutable generation")
	}
	if _, err = materialapi.MaterializeSHADiPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = materialapi.MaterializeSHADiPlan(plan, opts); err == nil {
		t.Fatal("changed startup script remained qualified")
	}
	plan.Generation += "-invalid"
	plan.Replicas.Files = map[string][]byte{"../outside": script}
	if _, err = materialapi.MaterializeSHADiPlan(plan, opts); err == nil {
		t.Fatal("replica artifact escaped its generated startup directory")
	}
}
