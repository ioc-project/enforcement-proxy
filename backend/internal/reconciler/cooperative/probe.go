// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cooperative

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

func ProbeClients(in Input, dir string) error {
	if len(in.Agents) == 0 {
		return errors.New("no clients")
	}
	if in.GatewayHost == "" {
		in.GatewayHost = "127.0.0.1"
	}
	for key := range in.Agents {
		if err := probeClient(in, dir, key); err != nil {
			return err
		}
	}
	return nil
}

func probeClient(in Input, exchange, key string) error {
	if !keyPattern.MatchString(key) {
		return errors.New("invalid key")
	}
	dir := filepath.Join(exchange, "client-"+key)
	cert, err := tls.LoadX509KeyPair(dir+"/client.crt", dir+"/client.key")
	if err != nil {
		return err
	}
	ca, err := os.ReadFile(dir + "/ca.crt")
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return errors.New("invalid CA")
	}
	for _, port := range []int{in.Port, in.InternalPort} {
		if port == 0 {
			continue
		}
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{cert}, ServerName: in.GatewayHost, MinVersion: tls.VersionTLS12})
		if err != nil {
			return err
		}
		if err := conn.Close(); err != nil {
			return err
		}
	}
	return nil
}
