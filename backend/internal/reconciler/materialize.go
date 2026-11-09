// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

type MaterializedPlan struct {
	OverridePath string
	ExpiresAt    time.Time
}

type materialIdentity struct {
	Installation string            `json:"installation"`
	Epoch        string            `json:"epoch"`
	Generation   string            `json:"generation"`
	GatewayHost  string            `json:"gateway_host"`
	SourceSANs   map[string]string `json:"source_sans"`
}

// The manifest stores public identities, file digests and the original expiry.
// It never contains private key bytes or arbitrary application environments.
type materialManifest struct {
	Version   int               `json:"version"`
	Identity  materialIdentity  `json:"identity"`
	Files     map[string]string `json:"files"`
	ExpiresAt time.Time         `json:"expires_at"`
}

var errMaterialIntegrity = errors.New("materialized generation or installation PKI failed integrity validation")

// MaterializeHTTPPlan publishes an immutable generation. The caller must hold
// the installation's exclusive controller lock through this operation. All
// paths after opening the selected output directory are confined by os.Root.
//
// Only each workload's own directory and the Envoy directory are mounted into
// their respective containers, read-only. They use 0755 directories and 0644
// leaf files (including leaf keys) because container UIDs differ from the host.
// The host root and PKI directory remain 0700; the CA key is 0600 and never part
// of any mounted directory. This is scoped Compose workload identity, not a
// claim of qualified per-instance credentials or automatic rotation.
func MaterializeHTTPPlan(plan HTTPPlan, opts EnvoyOptions) (MaterializedPlan, error) {
	if err := validateMaterialPlan(plan, opts); err != nil {
		return MaterializedPlan{}, err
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
	if err := root.Chmod(".", 0700); err != nil {
		return MaterializedPlan{}, err
	}
	if err := materialDirectory(root, "generations", 0700); err != nil {
		return MaterializedPlan{}, err
	}
	name := filepath.Join("generations", plan.Generation)
	_, existingErr := root.Lstat(name)
	if existingErr != nil && !errors.Is(existingErr, fs.ErrNotExist) {
		return MaterializedPlan{}, existingErr
	}
	ca, key, caPEM, err := materialCA(root, opts.Installation, existingErr == nil)
	if err != nil {
		return MaterializedPlan{}, err
	}
	if existingErr == nil {
		return verifyMaterialized(root, name, plan, opts, ca, caPEM)
	}
	stage, err := materialTempDirectory(root, "generations", ".pending-")
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer root.RemoveAll(stage)
	stageRoot, err := root.OpenRoot(stage)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer stageRoot.Close()
	files := materialArtifacts(plan)
	files["envoy/ca.crt"] = caPEM
	now := time.Now().UTC().Truncate(time.Second)
	server, serverKey, expiry, err := materialLeaf(ca, key, now, opts.GatewayHost, "")
	if err != nil {
		return MaterializedPlan{}, err
	}
	if _, err := verifyMaterialLeaf(server, serverKey, ca, opts.GatewayHost, ""); err != nil {
		return MaterializedPlan{}, err
	}
	files["envoy/server.crt"], files["envoy/server.key"] = server, serverKey
	for service, san := range plan.SourceSANs {
		cert, leafKey, expires, err := materialLeaf(ca, key, now, "", san)
		if err != nil {
			return MaterializedPlan{}, err
		}
		if _, err := verifyMaterialLeaf(cert, leafKey, ca, "", san); err != nil {
			return MaterializedPlan{}, err
		}
		base := "workloads/" + service + "/"
		files[base+"ca.crt"], files[base+"client.crt"], files[base+"client.key"] = caPEM, cert, leafKey
		if expires.Before(expiry) {
			expiry = expires
		}
	}
	manifest := materialManifest{Version: 1, Identity: materialIdentityFor(plan, opts), Files: map[string]string{}, ExpiresAt: expiry}
	for name, raw := range files {
		manifest.Files[name] = materialDigest(raw)
	}
	files["manifest.json"], err = json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return MaterializedPlan{}, err
	}
	dirs := materialDirectories(plan)
	for _, dir := range materialSortedNames(dirs) {
		if dir != "." {
			if err := stageRoot.Mkdir(dir, dirs[dir]); err != nil {
				return MaterializedPlan{}, err
			}
			if err := stageRoot.Chmod(dir, dirs[dir]); err != nil {
				return MaterializedPlan{}, err
			}
		}
	}
	for _, name := range materialSortedNames(files) {
		if err := materialWrite(stageRoot, name, files[name], 0644); err != nil {
			return MaterializedPlan{}, err
		}
	}
	for _, dir := range materialSortedNames(dirs) {
		if err := materialSyncDirectory(stageRoot, dir); err != nil {
			return MaterializedPlan{}, err
		}
	}
	// Recheck under the caller's exclusive lock; never replace even an empty
	// existing generation. Only a fully synced sibling is published by rename.
	if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	if err := root.Rename(stage, name); err != nil {
		return MaterializedPlan{}, err
	}
	if err := materialSyncDirectory(root, "generations"); err != nil {
		return MaterializedPlan{}, err
	}
	if err := materialSyncDirectory(root, "."); err != nil {
		return MaterializedPlan{}, err
	}
	return MaterializedPlan{OverridePath: filepath.Join(opts.OutputDirectory, name, "compose.override.json"), ExpiresAt: expiry}, nil
}

func validateMaterialPlan(plan HTTPPlan, opts EnvoyOptions) error {
	if !filepath.IsAbs(opts.OutputDirectory) || opts.OutputDirectory == string(filepath.Separator) || filepath.Clean(opts.OutputDirectory) != opts.OutputDirectory || !materialComponent(plan.Generation) || opts.Installation == "" || opts.Epoch == "" || !materialHost(opts.GatewayHost) || len(plan.SourceSANs) == 0 {
		return errors.New("materialization requires an absolute output directory and complete safe identity")
	}
	for service := range plan.Workloads {
		if !materialComponent(service) {
			return errors.New("materialization requires safe workload names")
		}
	}
	for service, san := range plan.SourceSANs {
		_, exists := plan.Workloads[service]
		u, err := url.Parse(san)
		if !exists || !materialComponent(service) || err != nil || u.Scheme != "spiffe" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
			return errors.New("materialization requires exact workload URI identities")
		}
	}
	if plan.Replicas != nil {
		for name := range plan.Replicas.Files {
			parts := strings.Split(name, "/")
			if len(parts) != 3 || parts[0] != "startup" || !materialComponent(parts[1]) || parts[2] != "start.sh" {
				return errors.New("invalid startup artifact path")
			}
		}
	}
	for _, raw := range materialArtifacts(plan) {
		if len(raw) == 0 || len(raw) > 16<<20 {
			return errors.New("materialization artifact is empty or oversized")
		}
	}
	return nil
}

func materialComponent(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 128 {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func materialHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func materialIdentityFor(plan HTTPPlan, opts EnvoyOptions) materialIdentity {
	return materialIdentity{opts.Installation, opts.Epoch, plan.Generation, opts.GatewayHost, plan.SourceSANs}
}

func materialArtifacts(plan HTTPPlan) map[string][]byte {
	files := map[string][]byte{"envoy/envoy.yaml": plan.EnvoyConfig, "envoy/sidecar-spec.yaml": plan.SidecarConfig, "compose.override.json": plan.ComposeOverride}
	if plan.Replicas != nil {
		for name, raw := range plan.Replicas.Files {
			files[name] = raw
		}
	}
	return files
}

func materialDirectories(plan HTTPPlan) map[string]fs.FileMode {
	dirs := map[string]fs.FileMode{".": 0700, "envoy": 0755, "workloads": 0700}
	if plan.Replicas != nil {
		dirs["startup"] = 0755
		for service := range plan.Replicas.Startup {
			dirs["startup/"+service] = 0755
		}
	}
	for service := range plan.SourceSANs {
		dirs["workloads/"+service] = 0755
	}
	return dirs
}

func materialSortedNames[V any](values map[string]V) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func materialDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func materialDirectory(root *os.Root, name string, mode fs.FileMode) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return root.Mkdir(name, mode)
	}
	if err != nil || !info.IsDir() || info.Mode().Perm() != mode {
		return errMaterialIntegrity
	}
	return nil
}

func materialTempDirectory(root *os.Root, parent, prefix string) (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	name := filepath.Join(parent, prefix+hex.EncodeToString(token[:]))
	return name, root.Mkdir(name, 0700)
}

func materialWrite(root *os.Root, name string, raw []byte, mode fs.FileMode) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

func materialSyncDirectory(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func materialRead(root *os.Root, name string, mode fs.FileMode) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != mode || info.Size() > 16<<20 {
		return nil, errMaterialIntegrity
	}
	return root.ReadFile(name)
}

func materialCA(root *os.Root, installation string, existingGeneration bool) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	_, err := root.Lstat("pki")
	if err == nil {
		if err := materialDirectory(root, "pki", 0700); err != nil {
			return nil, nil, nil, err
		}
		certPEM, certErr := materialRead(root, "pki/ca.crt", 0644)
		keyPEM, keyErr := materialRead(root, "pki/ca.key", 0600)
		if certErr != nil || keyErr != nil {
			return nil, nil, nil, errMaterialIntegrity
		}
		cert, key, err := materialKeyPair(certPEM, keyPEM)
		if err != nil || !cert.IsCA || !cert.BasicConstraintsValid || cert.KeyUsage&x509.KeyUsageCertSign == 0 || cert.Subject.CommonName != "ioc installation "+shortHash(installation) || cert.CheckSignatureFrom(cert) != nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
			return nil, nil, nil, errMaterialIntegrity
		}
		return cert, key, certPEM, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || existingGeneration {
		return nil, nil, nil, errMaterialIntegrity
	}
	entries, err := fs.ReadDir(root.FS(), "generations")
	if err != nil || len(entries) != 0 {
		return nil, nil, nil, errMaterialIntegrity
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := materialSerial()
	if err != nil {
		return nil, nil, nil, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "ioc installation " + shortHash(installation)}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, MaxPathLen: 0, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	certPEM, keyPEM, cert, err := materialCertificate(template, template, key, key)
	if err != nil {
		return nil, nil, nil, err
	}
	stage, err := materialTempDirectory(root, ".", ".pki-")
	if err != nil {
		return nil, nil, nil, err
	}
	defer root.RemoveAll(stage)
	if err := materialWrite(root, filepath.Join(stage, "ca.crt"), certPEM, 0644); err != nil {
		return nil, nil, nil, err
	}
	if err := materialWrite(root, filepath.Join(stage, "ca.key"), keyPEM, 0600); err != nil {
		return nil, nil, nil, err
	}
	if err := materialSyncDirectory(root, stage); err != nil {
		return nil, nil, nil, err
	}
	if _, err := root.Lstat("pki"); !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil, errMaterialIntegrity
	}
	if err := root.Rename(stage, "pki"); err != nil {
		return nil, nil, nil, err
	}
	if err := materialSyncDirectory(root, "."); err != nil {
		return nil, nil, nil, err
	}
	return cert, key, certPEM, nil
}

func materialSerial() (*big.Int, error) {
	value, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err == nil && value.Sign() == 0 {
		return materialSerial()
	}
	return value, err
}

func materialCertificate(template, issuer *x509.Certificate, key, issuerKey *ecdsa.PrivateKey) ([]byte, []byte, *x509.Certificate, error) {
	der, err := x509.CreateCertificate(rand.Reader, template, issuer, &key.PublicKey, issuerKey)
	if err != nil {
		return nil, nil, nil, errors.New("cannot issue materialization certificate")
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, errMaterialIntegrity
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), cert, nil
}

func materialLeaf(ca *x509.Certificate, issuer *ecdsa.PrivateKey, now time.Time, host, san string) ([]byte, []byte, time.Time, error) {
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
	if !now.Before(expiry) {
		return nil, nil, time.Time{}, errMaterialIntegrity
	}
	template := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-5 * time.Minute), NotAfter: expiry, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature}
	if host != "" {
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = []net.IP{ip}
		} else {
			template.DNSNames = []string{host}
		}
	} else {
		u, err := url.Parse(san)
		if err != nil {
			return nil, nil, time.Time{}, errMaterialIntegrity
		}
		template.URIs = []*url.URL{u}
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	certPEM, keyPEM, _, err := materialCertificate(template, ca, key, issuer)
	return certPEM, keyPEM, expiry, err
}

func materialKeyPair(certPEM, keyPEM []byte) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil || len(pair.Certificate) != 1 {
		return nil, nil, errMaterialIntegrity
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
	if err != nil || !ok || key.Curve != elliptic.P256() {
		return nil, nil, errMaterialIntegrity
	}
	return cert, key, nil
}

func verifyMaterialized(root *os.Root, name string, plan HTTPPlan, opts EnvoyOptions, ca *x509.Certificate, caPEM []byte) (MaterializedPlan, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	generation, err := root.OpenRoot(name)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer generation.Close()
	raw, err := materialRead(generation, "manifest.json", 0644)
	var manifest materialManifest
	if err != nil || json.Unmarshal(raw, &manifest) != nil || manifest.Version != 1 || !reflect.DeepEqual(manifest.Identity, materialIdentityFor(plan, opts)) || !time.Now().Before(manifest.ExpiresAt) {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	expected := materialArtifacts(plan)
	expected["envoy/ca.crt"], expected["envoy/server.crt"], expected["envoy/server.key"] = caPEM, nil, nil
	for service := range plan.SourceSANs {
		base := "workloads/" + service + "/"
		expected[base+"ca.crt"], expected[base+"client.crt"], expected[base+"client.key"] = caPEM, nil, nil
	}
	if len(manifest.Files) != len(expected) {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	files := map[string][]byte{}
	for file, want := range expected {
		raw, err := materialRead(generation, file, 0644)
		if err != nil || manifest.Files[file] != materialDigest(raw) || want != nil && !bytes.Equal(raw, want) {
			return MaterializedPlan{}, errMaterialIntegrity
		}
		files[file] = raw
	}
	dirs := materialDirectories(plan)
	if err := fs.WalkDir(generation.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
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
	expiry, err := verifyMaterialLeaf(files["envoy/server.crt"], files["envoy/server.key"], ca, opts.GatewayHost, "")
	if err != nil {
		return MaterializedPlan{}, err
	}
	for service, san := range plan.SourceSANs {
		base := "workloads/" + service + "/"
		expires, err := verifyMaterialLeaf(files[base+"client.crt"], files[base+"client.key"], ca, "", san)
		if err != nil {
			return MaterializedPlan{}, err
		}
		if expires.Before(expiry) {
			expiry = expires
		}
	}
	if !expiry.Equal(manifest.ExpiresAt) {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	return MaterializedPlan{OverridePath: filepath.Join(opts.OutputDirectory, name, "compose.override.json"), ExpiresAt: manifest.ExpiresAt}, nil
}

func verifyMaterialLeaf(certPEM, keyPEM []byte, ca *x509.Certificate, host, san string) (time.Time, error) {
	cert, _, err := materialKeyPair(certPEM, keyPEM)
	if err != nil || cert.IsCA || cert.KeyUsage != x509.KeyUsageDigitalSignature || cert.NotAfter.After(ca.NotAfter) || cert.NotAfter.Sub(cert.NotBefore) > 24*time.Hour+5*time.Minute {
		return time.Time{}, errMaterialIntegrity
	}
	usage := x509.ExtKeyUsageServerAuth
	if host == "" {
		usage = x509.ExtKeyUsageClientAuth
		if len(cert.URIs) != 1 || cert.URIs[0].String() != san || len(cert.DNSNames) != 0 || len(cert.IPAddresses) != 0 {
			return time.Time{}, errMaterialIntegrity
		}
	} else if len(cert.URIs) != 0 || len(cert.DNSNames)+len(cert.IPAddresses) != 1 {
		return time.Time{}, errMaterialIntegrity
	}
	if len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != usage {
		return time.Time{}, errMaterialIntegrity
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: host, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
		return time.Time{}, errMaterialIntegrity
	}
	return cert.NotAfter, nil
}
