// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"crypto/x509"
)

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
