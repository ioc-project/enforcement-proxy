// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
)

const MaterialIssuedAnnotation = "ioc.cisco.com/openshell-material-issued"

const BindingUIDAnnotation = "ioc.cisco.com/binding-uid"

const TrustHashAnnotation = "ioc.cisco.com/openshell-trust-sha256"

type Material struct {
	Name, Namespace, GatewayID, Audience string
	Trust                                *corev1.Secret
	ExpiresAt                            time.Time
	GatewayConfig                        string
}

func openShellSerial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		panic("cryptographic random source unavailable")
	}
	return n
}

func openShellPEM(kind string, raw []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: raw})
}

func NewTrust(name, namespace string) (map[string][]byte, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: openShellSerial(), Subject: pkix.Name{CommonName: name + " OpenShell CA"}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		return nil, err
	}
	data := map[string][]byte{"ca.crt": openShellPEM("CERTIFICATE", der)}
	for _, role := range []string{"gateway", "client", "middleware"} {
		leafPub, leafKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		cert := &x509.Certificate{SerialNumber: openShellSerial(), Subject: pkix.Name{CommonName: name + "-" + role}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{name + "-" + role, name + "-" + role + "." + namespace + ".svc", name + "-" + role + "." + namespace + ".svc.cluster.local"}}
		if role == "client" {
			cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
			cert.DNSNames = nil
		}
		der, err = x509.CreateCertificate(rand.Reader, cert, ca, leafPub, key)
		if err != nil {
			return nil, err
		}
		private, err := x509.MarshalPKCS8PrivateKey(leafKey)
		if err != nil {
			return nil, err
		}
		data[role+".crt"] = openShellPEM("CERTIFICATE", der)
		data[role+".key"] = openShellPEM("PRIVATE KEY", private)
	}
	jwtPub, jwtKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(jwtKey)
	if err != nil {
		return nil, err
	}
	public, err := x509.MarshalPKIXPublicKey(jwtPub)
	if err != nil {
		return nil, err
	}
	data["signing.pem"] = openShellPEM("PRIVATE KEY", private)
	data["public.pem"] = openShellPEM("PUBLIC KEY", public)
	data["kid"] = []byte(common.Hash(public)[:32])
	kek := make([]byte, 32)
	if _, err = rand.Read(kek); err != nil {
		return nil, err
	}
	data["credential-kek"] = []byte(base64.StdEncoding.EncodeToString(kek))
	return data, nil
}

func ValidateTrust(data map[string][]byte, name, namespace string) (time.Time, error) {
	invalid := fmt.Errorf("OpenShell persisted trust is invalid or expired")
	if kek, err := base64.StdEncoding.DecodeString(string(data["credential-kek"])); err != nil || len(kek) != 32 {
		return time.Time{}, invalid
	}
	block, rest := pem.Decode(data["ca.crt"])
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return time.Time{}, invalid
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	now := time.Now()
	if err != nil || !ca.IsCA || now.Before(ca.NotBefore) || !now.Add(time.Hour).Before(ca.NotAfter) || ca.CheckSignatureFrom(ca) != nil {
		return time.Time{}, invalid
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	expiry := ca.NotAfter
	for _, role := range []string{"gateway", "client", "middleware"} {
		pair, err := tls.X509KeyPair(data[role+".crt"], data[role+".key"])
		if err != nil || len(pair.Certificate) != 1 {
			return time.Time{}, invalid
		}
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return time.Time{}, invalid
		}
		opts := x509.VerifyOptions{Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSName: name + "-" + role + "." + namespace + ".svc"}
		if role == "client" {
			opts.KeyUsages = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
			opts.DNSName = ""
		}
		if _, err = leaf.Verify(opts); err != nil || !now.Add(time.Hour).Before(leaf.NotAfter) {
			return time.Time{}, invalid
		}
		if leaf.NotAfter.Before(expiry) {
			expiry = leaf.NotAfter
		}
	}
	block, rest = pem.Decode(data["signing.pem"])
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return time.Time{}, invalid
	}
	private, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return time.Time{}, invalid
	}
	key, ok := private.(ed25519.PrivateKey)
	if !ok {
		return time.Time{}, invalid
	}
	block, rest = pem.Decode(data["public.pem"])
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return time.Time{}, invalid
	}
	public, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return time.Time{}, invalid
	}
	pub, ok := public.(ed25519.PublicKey)
	if !ok || !bytes.Equal(pub, key.Public().(ed25519.PublicKey)) || string(data["kid"]) != common.Hash(block.Bytes)[:32] {
		return time.Time{}, invalid
	}
	return expiry, nil
}
