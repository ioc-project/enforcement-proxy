// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/shadiverifier"
)

// SHADiIdentityMaterial is private generation material. Callers must distribute
// only each trusted host's own output directory; never mount this entire map.
type SHADiIdentityMaterial struct {
	Seed, DID            string
	Certificate, Key, CA []byte
}

// RenderSHADiArtifacts is shared by platform appliers. It only renders supplied
// real cryptographic identities; it cannot mint or infer a CFN identity.
func RenderSHADiArtifacts(plan HTTPPlan, opts SHADiOptions, hosts map[string]SHADiIdentityMaterial, server SHADiIdentityMaterial, activation *runtimegate.Reference) (map[string][]byte, error) {
	if plan.SHADi == nil || activation == nil || len(hosts) != len(plan.SHADi.Hosts) {
		return nil, errors.New("complete SHADi generation required")
	}
	files := map[string][]byte{"compose.override.json": plan.ComposeOverride, "verifier/ca.crt": server.CA, "verifier/client.crt": server.Certificate, "verifier/client.key": server.Key}
	registry := shadiverifier.Config{Routes: plan.SHADi.Routes, Activation: activation}
	members := []string{}
	for _, key := range materialSortedNames(plan.SHADi.Hosts) {
		h := plan.SHADi.Hosts[key]
		m, ok := hosts[key]
		if !ok || m.Seed == "" || !strings.HasPrefix(m.DID, "did:key:") || len(m.Certificate) == 0 || len(m.Key) == 0 || len(m.CA) == 0 {
			return nil, errors.New("SHADi cryptographic material is incomplete")
		}
		id := h.Identity
		id.DID = m.DID
		registry.Hosts = append(registry.Hosts, id)
		members = append(members, m.DID)
	}
	slices.Sort(members)
	members = slices.Compact(members)
	if err := registry.Validate(); err != nil {
		return nil, err
	}
	files["verifier/config.json"], _ = json.MarshalIndent(registry, "", "  ")
	// Native MCP uses a shared transport secret per immutable generation, supplied
	// by the materializer in server.Seed. This is never a canonical logical ID.
	for _, key := range materialSortedNames(plan.SHADi.Hosts) {
		h := plan.SHADi.Hosts[key]
		m := hosts[key]
		prefix := "hosts/" + key + "/"
		files[prefix+"ca.crt"], files[prefix+"client.crt"], files[prefix+"client.key"] = m.CA, m.Certificate, m.Key
		files[prefix+"seed"], files[prefix+"did"], files[prefix+"members"] = []byte(m.Seed), []byte(m.DID), []byte(strings.Join(members, ","))
		auth := "https://" + opts.VerifierHost + ":" + strconvPort(opts.ListenerPort) + "/evaluate"
		if h.Role == "client" || h.Role == "server" {
			destination, endpoint := "", h.Executor
			if h.Role == "client" {
				for _, route := range plan.SHADi.Routes {
					if route.Source == h.Identity.LocalAgent && route.Protocol == "mcp" {
						for _, peer := range plan.SHADi.Hosts {
							if peer.Identity.LocalAgent == route.Destination {
								if destination != "" && destination != peer.Identity.SLIMName {
									return nil, errors.New("native MCP source has multiple unsupported destinations")
								}
								destination, endpoint = peer.Identity.SLIMName, peer.Endpoint
							}
						}
					}
				}
			} else {
				destination = h.Identity.SLIMName
			}
			if destination == "" || endpoint == "" || server.Seed == "" {
				return nil, errors.New("native MCP endpoint, destination or transport secret missing")
			}
			files[prefix+"mcp-secret"] = []byte(server.Seed)
			files[prefix+"mcp.json"], _ = json.MarshalIndent(map[string]any{"activation": activation, "local_agent": h.Identity.LocalAgent, "slim_name": h.Identity.SLIMName, "destination": destination, "endpoint": endpoint, "authorization_url": auth, "credentials": "/credentials"}, "", "  ")
		} else {
			peers := map[string]any{}
			preconnect := []string{}
			for _, peerKey := range materialSortedNames(plan.SHADi.Hosts) {
				peer := plan.SHADi.Hosts[peerKey]
				if peerKey == key || peer.Role == "client" || peer.Role == "server" {
					continue
				}
				peers[peer.Identity.LocalAgent] = map[string]string{"did": hosts[peerKey].DID, "slim_name": peer.Identity.SLIMName, "endpoint": peer.Endpoint}
			}
			for _, route := range plan.SHADi.Routes {
				if route.Source == h.Identity.LocalAgent && route.Protocol == "a2a" {
					preconnect = append(preconnect, route.Destination)
				}
			}
			slices.Sort(preconnect)
			preconnect = slices.Compact(preconnect)
			files[prefix+"host.json"], _ = json.MarshalIndent(map[string]any{"activation": activation, "local_agent": h.Identity.LocalAgent, "slim_name": h.Identity.SLIMName, "listen": "0.0.0.0:" + strconvPort(h.ListenPort), "credentials": "/credentials", "authorization_url": auth, "peers": peers, "preconnect": preconnect}, "", "  ")
		}
	}
	if plan.Replicas != nil {
		for name, raw := range plan.Replicas.Files {
			if !shadiReplicaArtifactPath(name) || len(raw) == 0 || len(raw) > 16<<20 {
				return nil, errors.New("invalid generated replica startup artifact")
			}
			if _, exists := files[name]; exists {
				return nil, errors.New("generated replica artifact collision")
			}
			files[name] = bytes.Clone(raw)
		}
	}
	return files, nil
}
func strconvPort(v int) string { // URL construction uses a validated numeric port.
	raw, _ := json.Marshal(v)
	return string(raw)
}

type shadiManifest struct {
	Version                         int `json:"version"`
	Installation, Epoch, Generation string
	ExpiresAt                       time.Time
	Files                           map[string]string
}

// MaterializeSHADiPlan publishes an immutable generation under the controller's
// exclusive installation lock. The installed host binary derives each DID
// using the exact pinned SHADi identity implementation.
func MaterializeSHADiPlan(plan HTTPPlan, opts SHADiOptions) (MaterializedPlan, error) {
	if plan.SHADi == nil || !materialComponent(plan.Generation) || !filepath.IsAbs(opts.OutputDirectory) || filepath.Clean(opts.OutputDirectory) != opts.OutputDirectory || opts.OutputDirectory == "/" || opts.Installation == "" || opts.Epoch == "" {
		return MaterializedPlan{}, errors.New("complete SHADi materialization identity required")
	}
	if err := os.Mkdir(opts.OutputDirectory, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return MaterializedPlan{}, err
	}
	info, err := os.Lstat(opts.OutputDirectory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	root, err := os.OpenRoot(opts.OutputDirectory)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer root.Close()
	if err = root.Chmod(".", 0700); err != nil {
		return MaterializedPlan{}, err
	}
	if err = materialDirectory(root, "generations", 0700); err != nil {
		return MaterializedPlan{}, err
	}
	name := filepath.Join("generations", plan.Generation)
	_, exists := root.Lstat(name)
	if exists != nil && !errors.Is(exists, fs.ErrNotExist) {
		return MaterializedPlan{}, exists
	}
	ca, key, caPEM, err := materialCA(root, opts.Installation, exists == nil)
	if err != nil {
		return MaterializedPlan{}, err
	}
	if exists == nil {
		return verifySHADiMaterial(root, name, plan, opts, ca, caPEM)
	}
	stage, err := materialTempDirectory(root, "generations", ".pending-")
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer root.RemoveAll(stage)
	staged, err := root.OpenRoot(stage)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer staged.Close()
	hosts, err := issueSHADiTransports(plan, opts.IdentityBinary)
	if err != nil {
		return MaterializedPlan{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	cert, leafKey, expiry, err := shadiLeaf(ca, key, now, opts.VerifierHost, "")
	if err != nil {
		return MaterializedPlan{}, err
	}
	secret, err := shadiSeed()
	if err != nil {
		return MaterializedPlan{}, err
	}
	server := SHADiIdentityMaterial{Seed: secret, Certificate: cert, Key: leafKey, CA: caPEM}
	for _, service := range materialSortedNames(plan.SHADi.Hosts) {
		host := plan.SHADi.Hosts[service]
		transport := hosts[service]
		cert, leafKey, expires, err := shadiLeaf(ca, key, now, shadiHostDNS(host), host.Identity.CertificateURI)
		if err != nil {
			return MaterializedPlan{}, err
		}
		if expires.Before(expiry) {
			expiry = expires
		}
		hosts[service] = SHADiIdentityMaterial{transport.Seed, transport.DID, cert, leafKey, caPEM}
	}
	activation := &runtimegate.Reference{Path: "/etc/ioc/control/control.json", Epoch: opts.Epoch, Generation: plan.Generation}
	files, err := RenderSHADiArtifacts(plan, opts, hosts, server, activation)
	if err != nil {
		return MaterializedPlan{}, err
	}
	manifest := shadiManifest{Version: 1, Installation: opts.Installation, Epoch: opts.Epoch, Generation: plan.Generation, ExpiresAt: expiry, Files: map[string]string{}}
	for name, raw := range files {
		manifest.Files[name] = materialDigest(raw)
	}
	files["manifest.json"], _ = json.MarshalIndent(manifest, "", "  ")
	dirs := shadiDirectories(plan)
	for _, dir := range materialSortedNames(dirs) {
		if dir != "." {
			if err = staged.Mkdir(dir, dirs[dir]); err != nil {
				return MaterializedPlan{}, err
			}
			if err = staged.Chmod(dir, dirs[dir]); err != nil {
				return MaterializedPlan{}, err
			}
		}
	}
	for _, file := range materialSortedNames(files) {
		if err = materialWrite(staged, file, files[file], 0644); err != nil {
			return MaterializedPlan{}, err
		}
	}
	for _, dir := range materialSortedNames(dirs) {
		if err = materialSyncDirectory(staged, dir); err != nil {
			return MaterializedPlan{}, err
		}
	}
	if _, err = root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	if err = root.Rename(stage, name); err != nil {
		return MaterializedPlan{}, err
	}
	if err = materialSyncDirectory(root, "generations"); err != nil {
		return MaterializedPlan{}, err
	}
	if err = materialSyncDirectory(root, "."); err != nil {
		return MaterializedPlan{}, err
	}
	return MaterializedPlan{OverridePath: filepath.Join(opts.OutputDirectory, name, "compose.override.json"), ExpiresAt: expiry}, nil
}
func shadiDirectories(plan HTTPPlan) map[string]fs.FileMode {
	dirs := map[string]fs.FileMode{".": 0700, "hosts": 0700, "verifier": 0755}
	for service := range plan.SHADi.Hosts {
		dirs["hosts/"+service] = 0755
	}
	if plan.Replicas != nil {
		for name := range plan.Replicas.Files {
			if shadiReplicaArtifactPath(name) {
				dirs["startup"] = 0755
				dirs[filepath.ToSlash(filepath.Dir(name))] = 0755
			}
		}
	}
	return dirs
}
func shadiSeed() (string, error) {
	var seed [32]byte
	_, err := rand.Read(seed[:])
	return hex.EncodeToString(seed[:]), err
}
func deriveSHADiDID(binary, alias, seed string) (string, error) {
	if binary == "" {
		binary = "ioc-shadi-identity"
	}
	f, err := os.CreateTemp("", "ioc-shadi-seed-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(seed); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "identity", alias, f.Name())
	cmd.WaitDelay = 100 * time.Millisecond
	var out bytes.Buffer
	cmd.Stdout = &out
	if err = cmd.Run(); err != nil || out.Len() > 4096 {
		return "", errors.New("installed SHADi identity implementation unavailable or failed")
	}
	did := strings.TrimSpace(out.String())
	if !strings.HasPrefix(did, "did:key:") || strings.ContainsAny(did, " \r\n\t") {
		return "", errors.New("SHADi identity implementation returned invalid DID")
	}
	return did, nil
}
func shadiLeaf(ca *x509.Certificate, issuer *ecdsa.PrivateKey, now time.Time, host, san string) ([]byte, []byte, time.Time, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	serial, err := materialSerial()
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	expiry := now.Add(24 * time.Hour)
	if ca.NotAfter.Before(expiry) {
		expiry = ca.NotAfter
	}
	template := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-5 * time.Minute), NotAfter: expiry, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, DNSNames: []string{host}}
	if san != "" {
		uri, err := url.Parse(san)
		if err != nil {
			return nil, nil, time.Time{}, err
		}
		template.URIs = []*url.URL{uri}
	}
	cert, rawKey, _, err := materialCertificate(template, ca, key, issuer)
	return cert, rawKey, expiry, err
}
func verifySHADiMaterial(root *os.Root, name string, plan HTTPPlan, opts SHADiOptions, ca *x509.Certificate, caPEM []byte) (MaterializedPlan, error) {
	generation, err := root.OpenRoot(name)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer generation.Close()
	raw, err := materialRead(generation, "manifest.json", 0644)
	var manifest shadiManifest
	if err != nil || json.Unmarshal(raw, &manifest) != nil || manifest.Version != 1 || manifest.Installation != opts.Installation || manifest.Epoch != opts.Epoch || manifest.Generation != plan.Generation || !time.Now().Before(manifest.ExpiresAt) {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	files := map[string][]byte{}
	for name, digest := range manifest.Files {
		if !fs.ValidPath(name) {
			return MaterializedPlan{}, errMaterialIntegrity
		}
		raw, err := materialRead(generation, name, 0644)
		if err != nil || materialDigest(raw) != digest {
			return MaterializedPlan{}, errMaterialIntegrity
		}
		files[name] = raw
	}
	dirs := shadiDirectories(plan)
	if err = fs.WalkDir(generation.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return errMaterialIntegrity
		}
		if entry.IsDir() {
			info, err := entry.Info()
			if err != nil || dirs[path] == 0 || info.Mode().Perm() != dirs[path] {
				return errMaterialIntegrity
			}
		} else if entry.Type()&os.ModeSymlink != 0 || path != "manifest.json" && files[path] == nil {
			return errMaterialIntegrity
		}
		return nil
	}); err != nil {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	cert, key, err := materialKeyPair(files["verifier/client.crt"], files["verifier/client.key"])
	if err != nil || !shadiVerifyCertificate(cert, ca, opts.VerifierHost, "") {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	_ = key
	expiry := cert.NotAfter
	server := SHADiIdentityMaterial{Certificate: files["verifier/client.crt"], Key: files["verifier/client.key"], CA: caPEM}
	hosts := map[string]SHADiIdentityMaterial{}
	for _, service := range materialSortedNames(plan.SHADi.Hosts) {
		base := "hosts/" + service + "/"
		host := plan.SHADi.Hosts[service]
		cert, _, err := materialKeyPair(files[base+"client.crt"], files[base+"client.key"])
		if err != nil || !shadiVerifyCertificate(cert, ca, shadiHostDNS(host), host.Identity.CertificateURI) {
			return MaterializedPlan{}, errMaterialIntegrity
		}
		if cert.NotAfter.Before(expiry) {
			expiry = cert.NotAfter
		}
		seed := string(files[base+"seed"])
		did, err := deriveSHADiDID(opts.IdentityBinary, host.Identity.LocalAgent, seed)
		if err != nil {
			return MaterializedPlan{}, err
		}
		hosts[service] = SHADiIdentityMaterial{seed, did, files[base+"client.crt"], files[base+"client.key"], caPEM}
		if host.Role == "server" || host.Role == "client" {
			secret := string(files[base+"mcp-secret"])
			if server.Seed != "" && server.Seed != secret {
				return MaterializedPlan{}, errMaterialIntegrity
			}
			server.Seed = secret
		}
	}
	expected, err := RenderSHADiArtifacts(plan, opts, hosts, server, &runtimegate.Reference{Path: "/etc/ioc/control/control.json", Epoch: opts.Epoch, Generation: plan.Generation})
	if err != nil || !reflect.DeepEqual(expected, files) || !expiry.Equal(manifest.ExpiresAt) {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	return MaterializedPlan{OverridePath: filepath.Join(opts.OutputDirectory, name, "compose.override.json"), ExpiresAt: expiry}, nil
}
func shadiVerifyCertificate(cert, ca *x509.Certificate, host, san string) bool {
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: host, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}); err != nil {
		return false
	}
	if san == "" {
		return len(cert.URIs) == 0
	}
	return len(cert.URIs) == 1 && cert.URIs[0].String() == san
}

// NewSHADiSigner bootstraps an installation CA for protected platform Secret
// persistence. Its private key must never be placed in a workload/host Secret.
func NewSHADiSigner(installation string) ([]byte, []byte, error) {
	if installation == "" {
		return nil, nil, errors.New("installation is required")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := materialSerial()
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "ioc installation " + shortHash(installation)}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, MaxPathLen: 0, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	cert, rawKey, _, err := materialCertificate(template, template, key, key)
	return cert, rawKey, err
}

// IssueSHADiArtifacts issues real per-host mTLS and DID material with a protected
// installation signer, then renders one immutable generation. Platform appliers
// persist/distribute each returned host directory separately and read-only.
func IssueSHADiArtifacts(plan HTTPPlan, opts SHADiOptions, caPEM, keyPEM []byte, activation *runtimegate.Reference) (map[string][]byte, time.Time, error) {
	if plan.SHADi == nil {
		return nil, time.Time{}, errors.New("SHADi generation required")
	}
	ca, key, err := materialKeyPair(caPEM, keyPEM)
	if err != nil || !ca.IsCA || ca.Subject.CommonName != "ioc installation "+shortHash(opts.Installation) || ca.CheckSignatureFrom(ca) != nil || time.Now().Before(ca.NotBefore) || !time.Now().Before(ca.NotAfter) {
		return nil, time.Time{}, errMaterialIntegrity
	}
	now := time.Now().UTC().Truncate(time.Second)
	cert, leafKey, expiry, err := shadiLeaf(ca, key, now, opts.VerifierHost, "")
	if err != nil {
		return nil, time.Time{}, err
	}
	secret, err := shadiSeed()
	if err != nil {
		return nil, time.Time{}, err
	}
	server := SHADiIdentityMaterial{Seed: secret, Certificate: cert, Key: leafKey, CA: caPEM}
	hosts, err := issueSHADiTransports(plan, opts.IdentityBinary)
	if err != nil {
		return nil, time.Time{}, err
	}
	for _, service := range materialSortedNames(plan.SHADi.Hosts) {
		h := plan.SHADi.Hosts[service]
		transport := hosts[service]
		cert, key, expires, err := shadiLeaf(ca, key, now, shadiHostDNS(h), h.Identity.CertificateURI)
		if err != nil {
			return nil, time.Time{}, err
		}
		if expires.Before(expiry) {
			expiry = expires
		}
		hosts[service] = SHADiIdentityMaterial{transport.Seed, transport.DID, cert, key, caPEM}
	}
	files, err := RenderSHADiArtifacts(plan, opts, hosts, server, activation)
	return files, expiry, err
}

// IssueSHADiPhysicalHost preserves the generation's logical transport identity
// while issuing a distinct credential for the Pod admitted by the controller.
// It returns only that host's directory; installation signing keys stay private.
func IssueSHADiPhysicalHost(host SHADiHost, stableFiles map[string][]byte, opts SHADiOptions, caPEM, keyPEM []byte, podUID string) (map[string][]byte, shadiverifier.Host, time.Time, error) {
	if !materialComponent(host.Service) || !materialComponent(podUID) || host.Identity.CertificateURI == "" || opts.Installation == "" {
		return nil, shadiverifier.Host{}, time.Time{}, errors.New("qualified host and physical Pod UID required")
	}
	ca, key, err := materialKeyPair(caPEM, keyPEM)
	if err != nil || !ca.IsCA || ca.Subject.CommonName != "ioc installation "+shortHash(opts.Installation) || ca.CheckSignatureFrom(ca) != nil || time.Now().Before(ca.NotBefore) || !time.Now().Before(ca.NotAfter) {
		return nil, shadiverifier.Host{}, time.Time{}, errMaterialIntegrity
	}
	prefix := "hosts/" + host.Service + "/"
	directory := map[string][]byte{}
	for name, raw := range stableFiles {
		if strings.HasPrefix(name, prefix) {
			leaf := strings.TrimPrefix(name, prefix)
			if !materialComponent(leaf) {
				return nil, shadiverifier.Host{}, time.Time{}, errMaterialIntegrity
			}
			directory[leaf] = bytes.Clone(raw)
		}
	}
	seed, did := string(directory["seed"]), string(directory["did"])
	if seed == "" || !strings.HasPrefix(did, "did:key:") {
		return nil, shadiverifier.Host{}, time.Time{}, errMaterialIntegrity
	}
	registry := host.Identity
	registry.DID = did
	registry.CertificateURI += "/pod/" + url.PathEscape(podUID)
	cert, leafKey, expiry, err := shadiLeaf(ca, key, time.Now().UTC().Truncate(time.Second), shadiHostDNS(host), registry.CertificateURI)
	if err != nil {
		return nil, shadiverifier.Host{}, time.Time{}, err
	}
	directory["ca.crt"], directory["client.crt"], directory["client.key"] = bytes.Clone(caPEM), cert, leafKey
	return directory, registry, expiry, nil
}

func shadiHostDNS(host SHADiHost) string {
	if host.LogicalService != "" {
		return host.LogicalService
	}
	return host.Service
}

// Explicit replica groups retain one transport identity, while callers issue
// a unique leaf key and certificate URI for every physical host directory.
func issueSHADiTransports(plan HTTPPlan, binary string) (map[string]SHADiIdentityMaterial, error) {
	if plan.SHADi == nil {
		return nil, errors.New("SHADi plan is required")
	}
	identities := map[string]shadiverifier.Host{}
	groups := map[string]SHADiIdentityMaterial{}
	out := map[string]SHADiIdentityMaterial{}
	for _, service := range materialSortedNames(plan.SHADi.Hosts) {
		host := plan.SHADi.Hosts[service]
		group := shadiHostDNS(host)
		if !materialHost(group) {
			return nil, errors.New("SHADi transport group requires a qualified local DNS name")
		}
		identity := host.Identity
		identity.CertificateURI = ""
		identity.DID = ""
		if previous, ok := identities[group]; ok {
			if previous != identity {
				return nil, errors.New("replica transport group conflicts with declared canonical or transport identity")
			}
		} else {
			identities[group] = identity
			seed, err := shadiSeed()
			if err != nil {
				return nil, err
			}
			did, err := deriveSHADiDID(binary, host.Identity.LocalAgent, seed)
			if err != nil {
				return nil, err
			}
			groups[group] = SHADiIdentityMaterial{Seed: seed, DID: did}
		}
		out[service] = groups[group]
	}
	return out, nil
}

func shadiReplicaArtifactPath(name string) bool {
	parts := strings.Split(name, "/")
	return len(parts) == 3 && parts[0] == "startup" && runtimeServiceName(parts[1]) && parts[2] == "start.sh" && fs.ValidPath(name)
}
