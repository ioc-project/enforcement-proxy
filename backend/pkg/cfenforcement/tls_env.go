// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"strings"
)

// File references are validated in the controller, but resolved only by the
// workload's CF dial because owner credentials are mounted in that workload.
type tlsFiles struct{ caFile, certFile, keyFile, serverName string }

// ResolveTLS resolves protected file references at the point a host needs its
// transport credentials. ConfigFromEnv itself never opens those files.
func (c Config) ResolveTLS() (*tls.Config, error) {
	if c.tlsFiles != nil {
		return c.tlsFiles.load()
	}
	return c.TLSConfig, nil
}

func tlsFilesFromEnv(getenv func(string) string, plaintext bool) (*tlsFiles, error) {
	files := &tlsFiles{caFile: strings.TrimSpace(getenv("CF_ENFORCEMENT_TLS_CA_FILE")), certFile: strings.TrimSpace(getenv("CF_ENFORCEMENT_TLS_CERT_FILE")), keyFile: strings.TrimSpace(getenv("CF_ENFORCEMENT_TLS_KEY_FILE")), serverName: strings.TrimSpace(getenv("CF_ENFORCEMENT_TLS_SERVER_NAME"))}
	if files.caFile == "" && files.certFile == "" && files.keyFile == "" && files.serverName == "" {
		return nil, nil
	}
	if plaintext {
		return nil, fmt.Errorf("CF_ENFORCEMENT TLS settings cannot be combined with plaintext transport")
	}
	if (files.certFile == "") != (files.keyFile == "") {
		return nil, fmt.Errorf("CF_ENFORCEMENT_TLS_CERT_FILE and CF_ENFORCEMENT_TLS_KEY_FILE must be supplied together")
	}
	return files, nil
}
func (files *tlsFiles) load() (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: files.serverName}
	if files.caFile != "" {
		data, err := os.ReadFile(files.caFile)
		if err != nil {
			return nil, fmt.Errorf("CF_ENFORCEMENT_TLS_CA_FILE: %w", err)
		}
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM(data) {
			return nil, fmt.Errorf("CF_ENFORCEMENT_TLS_CA_FILE contains no certificates")
		}
	}
	if files.certFile != "" {
		certificate, err := tls.LoadX509KeyPair(files.certFile, files.keyFile)
		if err != nil {
			return nil, fmt.Errorf("CF_ENFORCEMENT client TLS identity: %w", err)
		}
		config.Certificates = []tls.Certificate{certificate}
	}
	return config, nil
}
