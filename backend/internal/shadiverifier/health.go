// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadiverifier

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"os"
	"time"
)

// CheckHealth checks the private listener using the component's own mTLS
// credential. It neither calls CF nor grants an authorization.
func CheckHealth(getenv func(string) string) error {
	raw, err := os.ReadFile(getenv("SHADI_VERIFIER_TLS_CA_FILE"))
	if err != nil {
		return errors.New("verifier trust unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return errors.New("verifier trust invalid")
	}
	pair, err := tls.LoadX509KeyPair(getenv("SHADI_VERIFIER_TLS_CERT_FILE"), getenv("SHADI_VERIFIER_TLS_KEY_FILE"))
	if err != nil || len(pair.Certificate) == 0 {
		return errors.New("verifier credential unavailable")
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || len(cert.DNSNames) != 1 {
		return errors.New("verifier server name unavailable")
	}
	address := getenv("SHADI_VERIFIER_ADDRESS")
	if address == "" {
		address = ":8443"
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{pair}, ServerName: cert.DNSNames[0], MinVersion: tls.VersionTLS12}, Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	response, err := client.Get("https://" + net.JoinHostPort("127.0.0.1", port) + "/metrics")
	if err != nil {
		return errors.New("verifier listener unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("verifier listener unhealthy")
	}
	return nil
}
