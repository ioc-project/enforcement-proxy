// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/handoff"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/cooperative"
)

// The stock Envoy installer mounts this entrypoint in the plugin volume.
// The baked-in Istio entrypoint must always use the native dispatcher.
func cooperativeMode(executable string, args []string) bool {
	return executable == "/etc/sidecar/plugins/ioc-proxy-entrypoint" && len(args) > 0 && args[0] == "cooperative"
}

func runCooperative(ctx context.Context, args []string) error {
	var in cooperative.Input
	if err := readInput(&in); err != nil {
		return err
	}
	switch {
	case len(args) == 1 && args[0] == "--ready":
		return cooperative.ProbeClients(in, "/exchange")
	case len(args) == 1 && args[0] == "--diagnose":
		return diagnose(in, os.Stdout)
	case len(args) != 0:
		return errors.New("invalid cooperative command")
	}
	generation, err := cooperative.Prepare(in)
	if err != nil {
		return err
	}
	if err = generation.Renew(); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/usr/local/bin/envoy", "-c", "/tmp/envoy/envoy.yaml", "--concurrency", "2", "--disable-hot-restart", "--log-level", "warning")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	failed := make(chan error, 1)
	if in.InternalPort != 0 {
		gate, err := generation.Gate()
		if err != nil {
			return err
		}
		closeHandoffs, err := handoff.Serve(in.InternalPort, in.MAS, in.Agents, generation.Callers, generation.Root, gate, failed)
		if err != nil {
			return err
		}
		defer closeHandoffs()
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-failed:
			_ = cmd.Process.Kill()
			<-done
			return fmt.Errorf("handoff listener: %w", err)
		case err := <-done:
			return err
		case <-ticker.C:
			if err := generation.Renew(); err != nil {
				_ = cmd.Process.Kill()
				<-done
				return fmt.Errorf("activation renewal: %w", err)
			}
		}
	}
}

func readInput(in *cooperative.Input) error {
	if raw := os.Getenv("IOC_COOPERATIVE_INPUT"); raw != "" {
		return cooperative.Decode([]byte(raw), in)
	}
	raw, err := os.ReadFile("/exchange/input.json")
	if err != nil {
		return err
	}
	return cooperative.Decode(raw, in)
}

// Check the network as seen by Envoy. Never send a credential or application body.
func reachable(address string) bool {
	conn, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func diagnose(in cooperative.Input, w io.Writer) error {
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
		"listeners": cooperative.ProbeClients(in, "/exchange") == nil,
	})
}
