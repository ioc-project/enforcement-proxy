// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package transporttls configures mutually authenticated private adapter transport.
package transporttls

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"
)

// ServerTLSConfig configures mutual TLS with private HTTPS adapters.
// Callers must additionally authorize the verified certificate's workload identity.
func ServerTLSConfig(caFile, certFile, keyFile string) (*tls.Config, error) {
	pool, certificate, err := loadMaterial(caFile, certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, ClientCAs: pool, Certificates: []tls.Certificate{certificate}, ClientAuth: tls.RequireAndVerifyClientCert}, nil
}

func loadMaterial(caFile, certFile, keyFile string) (*x509.CertPool, tls.Certificate, error) {
	if strings.TrimSpace(caFile) == "" || strings.TrimSpace(certFile) == "" || strings.TrimSpace(keyFile) == "" {
		return nil, tls.Certificate{}, errors.New("private transport mTLS: CA, certificate, and key files are required")
	}
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("private transport mTLS: read CA file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, tls.Certificate{}, errors.New("private transport mTLS: CA file contains no certificates")
	}
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("private transport mTLS: load certificate: %w", err)
	}
	return pool, certificate, nil
}
