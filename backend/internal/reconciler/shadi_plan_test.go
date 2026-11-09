// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/shadiverifier"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func shadiFixture(t *testing.T) (IdentityConfig, ComposeModel, SHADiOptions) {
	t.Helper()
	ids := IdentityConfig{MASID: "mas-canonical", Workloads: []WorkloadIdentity{{Reference: "compose:warehouse/service:planner", Kind: AgentResource, AgentID: "planner-canonical"}, {Reference: "compose:warehouse/service:worker", Kind: AgentResource, AgentID: "worker-canonical"}, {Reference: "compose:warehouse/service:tools", Kind: MCPResource, MCPServerID: "tools-canonical"}}}
	model := ComposeModel{Name: "warehouse", Services: map[string]ComposeService{
		"planner":      {Environment: map[string]string{"SHADI_HOST_SERVICE": "planner-host", "SHADI_MCP_HOST_SERVICE": "planner-mcp", "A2A_HTTP_URLS": `{"worker":"http://worker:8000/shadi/execute"}`, "MCP_SERVER_URL": "http://tools:8001/mcp", "SHADI_MCP_TOOLS": `["calculate"]`}},
		"worker":       {Environment: map[string]string{"SHADI_HOST_SERVICE": "worker-host"}},
		"tools":        {Environment: map[string]string{"SHADI_MCP_HOST_SERVICE": "tools-host"}},
		"planner-host": {Environment: map[string]string{"HOST_ROLE": "ingress"}, Volumes: []VolumeMount{{Type: "volume", Source: "planner-ipc", Target: "/run/host"}}},
		"worker-host":  {Environment: map[string]string{"HOST_ROLE": "http-executor", "HOST_EXECUTOR_URL": "http://worker:8000/shadi/execute"}},
		"planner-mcp":  {Environment: map[string]string{"MCP_ROLE": "client"}, Volumes: []VolumeMount{{Type: "volume", Source: "planner-mcp-ipc", Target: "/run/host"}}},
		"tools-host":   {Environment: map[string]string{"MCP_ROLE": "server"}}, "verifier": {},
	}}
	// Application and host must share the existing private IPC volume.
	app := model.Services["planner"]
	app.Volumes = []VolumeMount{{Type: "volume", Source: "planner-ipc", Target: "/run/host"}, {Type: "volume", Source: "planner-mcp-ipc", Target: "/run/mcp"}}
	model.Services["planner"] = app
	return ids, model, SHADiOptions{Installation: "warehouse", Epoch: "epoch", OutputDirectory: filepath.Join(t.TempDir(), "installation"), VerifierService: "verifier", VerifierHost: "verifier", ListenerPort: 8443}
}
func TestSHADiPlanCanonicalIdentityAndCompleteTopology(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	p, err := BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.SHADi.Hosts) != 4 || len(p.SHADi.Routes) != 2 {
		t.Fatalf("incomplete topology: %+v", p.SHADi)
	}
	for _, h := range p.SHADi.Hosts {
		if h.Identity.MASID != "mas-canonical" || strings.HasSuffix(h.Identity.AgentID, "-host") {
			t.Fatalf("alias replaced canonical identity: %+v", h)
		}
	}
	if p.Workloads["tools"].Environment["MCP_SERVER_ID"] != "tools-canonical" {
		t.Fatal("MCP ID not propagated")
	}
	if len(p.Workloads["planner-host"].Volumes) != 3 {
		t.Fatal("IPC or protected credentials mount missing")
	}
	var override map[string]any
	if json.Unmarshal(p.ComposeOverride, &override) != nil {
		t.Fatal("invalid override")
	}
	second, err := BuildSHADiPlan(ids, model, opts)
	if err != nil || second.Generation != p.Generation {
		t.Fatal("unstable generation")
	}
}
func TestSHADiMissingFactsStayInactive(t *testing.T) {
	for _, mutate := range []func(ComposeModel){func(m ComposeModel) { delete(m.Services["planner"].Environment, "SHADI_MCP_TOOLS") }, func(m ComposeModel) {
		m.Services["worker-host"].Environment["HOST_EXECUTOR_URL"] = "http://unscoped:8000/run"
	}, func(m ComposeModel) { s := m.Services["planner"]; s.Volumes = nil; m.Services["planner"] = s }} {
		ids, model, opts := shadiFixture(t)
		mutate(model)
		if _, err := BuildSHADiPlan(ids, model, opts); err == nil {
			t.Fatal("incomplete deployment activated")
		}
	}
}

func TestSHADiMaterializerFailsClosedWithoutIdentityImplementation(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	p, err := BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.IdentityBinary = filepath.Join(t.TempDir(), "not-installed")
	if _, err = MaterializeSHADiPlan(p, opts); err == nil {
		t.Fatal("minted transport identity without the installed SHADi implementation")
	}
	if _, err = os.Stat(filepath.Join(opts.OutputDirectory, "generations", p.Generation)); !os.IsNotExist(err) {
		t.Fatal("failed generation was published")
	}
}

func TestSHADiImmutableMaterialAndRealTLS(t *testing.T) {
	ids, model, opts := shadiFixture(t)
	p, err := BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	// This adapter stub isolates the installed Rust identity command. The
	// production path always executes the pinned ioc-shadi-identity helper.
	// Use actual valid Ed25519 did:key fixtures, never workload aliases as DIDs.
	binary := filepath.Join(t.TempDir(), "identity-helper")
	script := "#!/bin/sh\ncase \"$2\" in\n"
	for _, service := range materialSortedNames(p.SHADi.Hosts) {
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
	material, err := MaterializeSHADiPlan(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := MaterializeSHADiPlan(p, opts)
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
		if err != nil || !shadiVerifyCertificate(cert, ca, service, host.CertificateURI) {
			t.Fatal("host credential is not a real scoped mTLS certificate")
		}
	}
	if err = os.WriteFile(filepath.Join(base, "hosts", "planner-host", "host.json"), []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = MaterializeSHADiPlan(p, opts); err == nil {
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
	plan, err := BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	host := plan.SHADi.Hosts["planner-host"]
	caPEM, keyPEM, err := NewSHADiSigner(opts.Installation)
	if err != nil {
		t.Fatal(err)
	}
	stable := map[string][]byte{"hosts/planner-host/seed": []byte("stable-seed"), "hosts/planner-host/did": []byte("did:key:stable-logical-fixture"), "hosts/planner-host/host.json": []byte(`{"peers":{}}`)}
	first, firstRegistry, _, err := IssueSHADiPhysicalHost(host, stable, opts, caPEM, keyPEM, "pod-first")
	if err != nil {
		t.Fatal(err)
	}
	second, secondRegistry, _, err := IssueSHADiPhysicalHost(host, stable, opts, caPEM, keyPEM, "pod-second")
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
	if !shadiVerifyCertificate(cert, ca, "planner-host", firstRegistry.CertificateURI) || shadiVerifyCertificate(cert, ca, "planner-host", secondRegistry.CertificateURI) {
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
	plan, err := BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	material, err := MaterializeSHADiPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = MaterializeSHADiPlan(plan, opts); err != nil {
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
		did, err := deriveSHADiDID(binary, host.LocalAgent, string(seed))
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
	plan, err := BuildSHADiPlan(ids, model, opts)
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
	caPEM, keyPEM, err := NewSHADiSigner(opts.Installation)
	if err != nil {
		t.Fatal(err)
	}
	files, _, err := IssueSHADiArtifacts(plan, opts, caPEM, keyPEM, &runtimegate.Reference{Path: "/control.json", Epoch: opts.Epoch, Generation: plan.Generation})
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
	for prefix, host := range map[string]SHADiHost{first: original, second: replica} {
		block, _ := pem.Decode(files[prefix+"client.crt"])
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !shadiVerifyCertificate(cert, ca, "planner-host", host.Identity.CertificateURI) {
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
	if _, _, err = IssueSHADiArtifacts(plan, opts, caPEM, keyPEM, registry.Activation); err == nil {
		t.Fatal("replica group accepted conflicting canonical identity")
	}
}

func TestSHADiReplicaStartupArtifactsAreImmutableAndConfined(t *testing.T) {
	binary := os.Getenv("SHADI_IDENTITY_BINARY")
	if binary == "" {
		t.Skip("set SHADI_IDENTITY_BINARY for real issued generation verification")
	}
	ids, model, opts := shadiFixture(t)
	opts.IdentityBinary = binary
	plan, err := BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	script := []byte("#!/bin/sh\nexec /usr/local/bin/ioc-shadi-host\n")
	plan.Replicas = &ReplicaExpansion{Files: map[string][]byte{"startup/planner-host/start.sh": script}}
	material, err := MaterializeSHADiPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(material.OverridePath), "startup/planner-host/start.sh")
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, script) {
		t.Fatal("qualified startup artifact was not published in immutable generation")
	}
	if _, err = MaterializeSHADiPlan(plan, opts); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = MaterializeSHADiPlan(plan, opts); err == nil {
		t.Fatal("changed startup script remained qualified")
	}
	plan.Generation += "-invalid"
	plan.Replicas.Files = map[string][]byte{"../outside": script}
	if _, err = MaterializeSHADiPlan(plan, opts); err == nil {
		t.Fatal("replica artifact escaped its generated startup directory")
	}
}
