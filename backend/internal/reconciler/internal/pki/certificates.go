// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package pki owns installation signing material and adapter certificates.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

func CA(root *os.Root, installation string, existingGeneration bool) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	_, err := root.Lstat("pki")
	if err == nil {
		if err := artifactfs.Directory(root, "pki", 0700); err != nil {
			return nil, nil, nil, err
		}
		certPEM, certErr := artifactfs.Read(root, "pki/ca.crt", 0644)
		keyPEM, keyErr := artifactfs.Read(root, "pki/ca.key", 0600)
		if certErr != nil || keyErr != nil {
			return nil, nil, nil, artifactfs.ErrIntegrity
		}
		cert, key, err := KeyPair(certPEM, keyPEM)
		if err != nil || !cert.IsCA || !cert.BasicConstraintsValid || cert.KeyUsage&x509.KeyUsageCertSign == 0 || cert.Subject.CommonName != "ioc installation "+contract.ShortHash(installation) || cert.CheckSignatureFrom(cert) != nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
			return nil, nil, nil, artifactfs.ErrIntegrity
		}
		return cert, key, certPEM, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || existingGeneration {
		return nil, nil, nil, artifactfs.ErrIntegrity
	}
	entries, err := fs.ReadDir(root.FS(), "generations")
	if err != nil || len(entries) != 0 {
		return nil, nil, nil, artifactfs.ErrIntegrity
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := Serial()
	if err != nil {
		return nil, nil, nil, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "ioc installation " + contract.ShortHash(installation)}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, MaxPathLen: 0, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	certPEM, keyPEM, cert, err := Certificate(template, template, key, key)
	if err != nil {
		return nil, nil, nil, err
	}
	stage, err := artifactfs.TempDirectory(root, ".", ".pki-")
	if err != nil {
		return nil, nil, nil, err
	}
	defer root.RemoveAll(stage)
	if err := artifactfs.Write(root, filepath.Join(stage, "ca.crt"), certPEM, 0644); err != nil {
		return nil, nil, nil, err
	}
	if err := artifactfs.Write(root, filepath.Join(stage, "ca.key"), keyPEM, 0600); err != nil {
		return nil, nil, nil, err
	}
	if err := artifactfs.SyncDirectory(root, stage); err != nil {
		return nil, nil, nil, err
	}
	if _, err := root.Lstat("pki"); !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil, artifactfs.ErrIntegrity
	}
	if err := root.Rename(stage, "pki"); err != nil {
		return nil, nil, nil, err
	}
	if err := artifactfs.SyncDirectory(root, "."); err != nil {
		return nil, nil, nil, err
	}
	return cert, key, certPEM, nil
}

func Serial() (*big.Int, error) {
	value, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err == nil && value.Sign() == 0 {
		return Serial()
	}
	return value, err
}

func Certificate(template, issuer *x509.Certificate, key, issuerKey *ecdsa.PrivateKey) ([]byte, []byte, *x509.Certificate, error) {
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
		return nil, nil, nil, artifactfs.ErrIntegrity
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), cert, nil
}

func Leaf(ca *x509.Certificate, issuer *ecdsa.PrivateKey, now time.Time, host, san string) ([]byte, []byte, time.Time, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	serial, err := Serial()
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	expiry := now.Add(24 * time.Hour)
	if ca.NotAfter.Before(expiry) {
		expiry = ca.NotAfter
	}
	if !now.Before(expiry) {
		return nil, nil, time.Time{}, artifactfs.ErrIntegrity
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
			return nil, nil, time.Time{}, artifactfs.ErrIntegrity
		}
		template.URIs = []*url.URL{u}
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	certPEM, keyPEM, _, err := Certificate(template, ca, key, issuer)
	return certPEM, keyPEM, expiry, err
}

func KeyPair(certPEM, keyPEM []byte) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil || len(pair.Certificate) != 1 {
		return nil, nil, artifactfs.ErrIntegrity
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
	if err != nil || !ok || key.Curve != elliptic.P256() {
		return nil, nil, artifactfs.ErrIntegrity
	}
	return cert, key, nil
}
