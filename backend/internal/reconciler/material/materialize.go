// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package material publishes and verifies immutable adapter generations.
package material

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/pki"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material/publication"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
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
func MaterializeHTTPPlan(plan planmodel.HTTPPlan, opts planmodel.EnvoyOptions) (MaterializedPlan, error) {
	if err := publication.ValidatePlan(plan, opts); err != nil {
		return MaterializedPlan{}, err
	}
	if err := os.Mkdir(opts.OutputDirectory, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return MaterializedPlan{}, err
	}
	info, err := os.Lstat(opts.OutputDirectory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return MaterializedPlan{}, artifactfs.ErrIntegrity
	}
	root, err := os.OpenRoot(opts.OutputDirectory)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer root.Close()
	if err := root.Chmod(".", 0700); err != nil {
		return MaterializedPlan{}, err
	}
	if err := artifactfs.Directory(root, "generations", 0700); err != nil {
		return MaterializedPlan{}, err
	}
	name := filepath.Join("generations", plan.Generation)
	_, existingErr := root.Lstat(name)
	if existingErr != nil && !errors.Is(existingErr, fs.ErrNotExist) {
		return MaterializedPlan{}, existingErr
	}
	ca, key, caPEM, err := pki.CA(root, opts.Installation, existingErr == nil)
	if err != nil {
		return MaterializedPlan{}, err
	}
	if existingErr == nil {
		return verifyMaterialized(root, name, plan, opts, ca, caPEM)
	}
	stage, err := artifactfs.TempDirectory(root, "generations", ".pending-")
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer root.RemoveAll(stage)
	stageRoot, err := root.OpenRoot(stage)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer stageRoot.Close()
	files := publication.Artifacts(plan)
	files["envoy/ca.crt"] = caPEM
	now := time.Now().UTC().Truncate(time.Second)
	server, serverKey, expiry, err := pki.Leaf(ca, key, now, opts.GatewayHost, "")
	if err != nil {
		return MaterializedPlan{}, err
	}
	if _, err := verifyMaterialLeaf(server, serverKey, ca, opts.GatewayHost, ""); err != nil {
		return MaterializedPlan{}, err
	}
	files["envoy/server.crt"], files["envoy/server.key"] = server, serverKey
	for service, san := range plan.SourceSANs {
		cert, leafKey, expires, err := pki.Leaf(ca, key, now, "", san)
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
		manifest.Files[name] = artifactfs.Digest(raw)
	}
	files["manifest.json"], err = json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return MaterializedPlan{}, err
	}
	dirs := materialDirectories(plan)
	for _, dir := range contract.SortedNames(dirs) {
		if dir != "." {
			if err := stageRoot.Mkdir(dir, dirs[dir]); err != nil {
				return MaterializedPlan{}, err
			}
			if err := stageRoot.Chmod(dir, dirs[dir]); err != nil {
				return MaterializedPlan{}, err
			}
		}
	}
	for _, name := range contract.SortedNames(files) {
		if err := artifactfs.Write(stageRoot, name, files[name], 0644); err != nil {
			return MaterializedPlan{}, err
		}
	}
	for _, dir := range contract.SortedNames(dirs) {
		if err := artifactfs.SyncDirectory(stageRoot, dir); err != nil {
			return MaterializedPlan{}, err
		}
	}
	// Recheck under the caller's exclusive lock; never replace even an empty
	// existing generation. Only a fully synced sibling is published by rename.
	if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return MaterializedPlan{}, artifactfs.ErrIntegrity
	}
	if err := root.Rename(stage, name); err != nil {
		return MaterializedPlan{}, err
	}
	if err := artifactfs.SyncDirectory(root, "generations"); err != nil {
		return MaterializedPlan{}, err
	}
	if err := artifactfs.SyncDirectory(root, "."); err != nil {
		return MaterializedPlan{}, err
	}
	return MaterializedPlan{OverridePath: filepath.Join(opts.OutputDirectory, name, "compose.override.json"), ExpiresAt: expiry}, nil
}

func materialIdentityFor(plan planmodel.HTTPPlan, opts planmodel.EnvoyOptions) materialIdentity {
	return materialIdentity{opts.Installation, opts.Epoch, plan.Generation, opts.GatewayHost, plan.SourceSANs}
}

func materialDirectories(plan planmodel.HTTPPlan) map[string]fs.FileMode {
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

func verifyMaterialized(root *os.Root, name string, plan planmodel.HTTPPlan, opts planmodel.EnvoyOptions, ca *x509.Certificate, caPEM []byte) (MaterializedPlan, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return MaterializedPlan{}, artifactfs.ErrIntegrity
	}
	generation, err := root.OpenRoot(name)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer generation.Close()
	raw, err := artifactfs.Read(generation, "manifest.json", 0644)
	var manifest materialManifest
	if err != nil || json.Unmarshal(raw, &manifest) != nil || manifest.Version != 1 || !reflect.DeepEqual(manifest.Identity, materialIdentityFor(plan, opts)) || !time.Now().Before(manifest.ExpiresAt) {
		return MaterializedPlan{}, artifactfs.ErrIntegrity
	}
	expected := publication.Artifacts(plan)
	expected["envoy/ca.crt"], expected["envoy/server.crt"], expected["envoy/server.key"] = caPEM, nil, nil
	for service := range plan.SourceSANs {
		base := "workloads/" + service + "/"
		expected[base+"ca.crt"], expected[base+"client.crt"], expected[base+"client.key"] = caPEM, nil, nil
	}
	if len(manifest.Files) != len(expected) {
		return MaterializedPlan{}, artifactfs.ErrIntegrity
	}
	files := map[string][]byte{}
	for file, want := range expected {
		raw, err := artifactfs.Read(generation, file, 0644)
		if err != nil || manifest.Files[file] != artifactfs.Digest(raw) || want != nil && !bytes.Equal(raw, want) {
			return MaterializedPlan{}, artifactfs.ErrIntegrity
		}
		files[file] = raw
	}
	dirs := materialDirectories(plan)
	if err := fs.WalkDir(generation.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return artifactfs.ErrIntegrity
		}
		if entry.IsDir() {
			info, err := entry.Info()
			if err != nil || dirs[path] == 0 || info.Mode().Perm() != dirs[path] {
				return artifactfs.ErrIntegrity
			}
		} else if entry.Type()&os.ModeSymlink != 0 || path != "manifest.json" && files[path] == nil {
			return artifactfs.ErrIntegrity
		}
		return nil
	}); err != nil {
		return MaterializedPlan{}, artifactfs.ErrIntegrity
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
		return MaterializedPlan{}, artifactfs.ErrIntegrity
	}
	return MaterializedPlan{OverridePath: filepath.Join(opts.OutputDirectory, name, "compose.override.json"), ExpiresAt: manifest.ExpiresAt}, nil
}

func verifyMaterialLeaf(certPEM, keyPEM []byte, ca *x509.Certificate, host, san string) (time.Time, error) {
	cert, _, err := pki.KeyPair(certPEM, keyPEM)
	if err != nil || cert.IsCA || cert.KeyUsage != x509.KeyUsageDigitalSignature || cert.NotAfter.After(ca.NotAfter) || cert.NotAfter.Sub(cert.NotBefore) > 24*time.Hour+5*time.Minute {
		return time.Time{}, artifactfs.ErrIntegrity
	}
	usage := x509.ExtKeyUsageServerAuth
	if host == "" {
		usage = x509.ExtKeyUsageClientAuth
		if len(cert.URIs) != 1 || cert.URIs[0].String() != san || len(cert.DNSNames) != 0 || len(cert.IPAddresses) != 0 {
			return time.Time{}, artifactfs.ErrIntegrity
		}
	} else if len(cert.URIs) != 0 || len(cert.DNSNames)+len(cert.IPAddresses) != 1 {
		return time.Time{}, artifactfs.ErrIntegrity
	}
	if len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != usage {
		return time.Time{}, artifactfs.ErrIntegrity
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: host, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
		return time.Time{}, artifactfs.ErrIntegrity
	}
	return cert.NotAfter, nil
}
