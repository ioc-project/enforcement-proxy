// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io"
	"net"
	"net/url"
	"os"
	"time"
)

// Check the network as seen by Envoy. Never send a credential or application body.
func reachable(address string) bool {
	conn, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func diagnose(w io.Writer) error {
	var in input
	if err := readInput(&in); err != nil {
		return err
	}
	tcp := map[string]bool{"cf": reachable(os.Getenv("CF_ENFORCEMENT_ADDRESS"))}
	for key, value := range in.Settings {
		u, err := url.Parse(value)
		if err != nil {
			return err
		}
		port := u.Port()
		if port == "" {
			port = u.Scheme
		}
		tcp[key] = reachable(net.JoinHostPort(u.Hostname(), port))
	}
	return json.NewEncoder(w).Encode(map[string]any{
		"mas": in.MAS, "agents": in.Agents, "tcp": tcp,
		"listeners": probeClients(in, "/exchange") == nil,
	})
}
