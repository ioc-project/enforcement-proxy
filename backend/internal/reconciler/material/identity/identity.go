// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

func DID(binary, alias, seed string) (string, error) {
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

func VerifyCertificate(cert, ca *x509.Certificate, host, san string) bool {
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
