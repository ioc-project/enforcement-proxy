// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// ioc-python-gateway supervises one immutable, cooperative local Envoy.
// Only client leaves and rewritten endpoints cross the container boundary.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type input struct {
	Name         string
	Port         int
	InternalPort int `json:",omitempty"`
	MAS          string
	Agents       map[string]string
	Providers    []declaration.ExternalIdentity
	Settings     map[string]string
	MCPHost      string
	MCPID        string
	GatewayHost  string `json:",omitempty"`
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Use the HTTP planner's source slots as credential slots, not as inventory
// claims about host processes. No Docker discovery or workload adoption occurs.
func build(in input, opts plan.EnvoyOptions) (plan.HTTPPlan, error) {
	if len(in.Agents) == 0 || in.Port < 1024 || in.Port > 65535 || (in.InternalPort != 0 && (in.InternalPort < 1024 || in.InternalPort > 65535 || in.InternalPort == in.Port)) {
		return plan.HTTPPlan{}, errors.New("invalid Python clients or listener")
	}
	ids := declaration.IdentityConfig{MASID: in.MAS, ExternalDestinations: in.Providers}
	services := map[string]plan.ComposeService{"gateway": {}}
	for key, id := range in.Agents {
		if !keyPattern.MatchString(key) {
			return plan.HTTPPlan{}, errors.New("invalid agent key")
		}
		slot := "client-" + key
		services[slot] = plan.ComposeService{Environment: in.Settings}
		ids.Workloads = append(ids.Workloads, declaration.WorkloadIdentity{Reference: "compose:" + in.Name + "/service:" + slot, Kind: declaration.AgentResource, AgentID: id})
	}
	for setting := range in.Settings {
		switch setting {
		case "OPENAI_BASE_URL", "AI_GATEWAY_BASE_URL", "MCP_SERVER_URL":
		default:
			return plan.HTTPPlan{}, errors.New("unsupported Python destination")
		}
	}
	if in.MCPHost != "" {
		if _, exists := services[in.MCPHost]; exists {
			return plan.HTTPPlan{}, errors.New("conflicting MCP host")
		}
		services[in.MCPHost] = plan.ComposeService{}
		ids.Workloads = append(ids.Workloads, declaration.WorkloadIdentity{Reference: "compose:" + in.Name + "/service:" + in.MCPHost, Kind: declaration.MCPResource, MCPServerID: in.MCPID})
	}
	return plan.BuildHTTPPlan(ids, plan.ComposeModel{Name: in.Name, Services: services}, opts)
}

func publish(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".new", raw, 0600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

func clients(dir, root string, in input, p plan.HTTPPlan) error {
	routes := map[string]map[string]string{}
	for key := range in.Agents {
		slot := "client-" + key
		if err := os.MkdirAll(filepath.Join(dir, slot), 0700); err != nil {
			return err
		}
		for _, name := range []string{"client.crt", "client.key", "ca.crt"} {
			data, err := os.ReadFile(filepath.Join(root, "workloads", slot, name))
			if err != nil {
				return err
			}
			if err = os.WriteFile(filepath.Join(dir, slot, name), data, 0600); err != nil {
				return err
			}
		}
		endpoints := map[string]string{}
		for setting := range in.Settings {
			endpoints[setting] = p.Workloads[slot].Environment[setting]
			if endpoints[setting] == "" {
				return errors.New("missing client route")
			}
		}
		routes[key] = endpoints
	}
	return publish(filepath.Join(dir, "clients.json"), map[string]any{"port": in.Port, "internal_port": in.InternalPort, "host": in.GatewayHost, "routes": routes, "agents": in.Agents, "mas": in.MAS})
}

func readInput(in *input) error {
	if raw := os.Getenv("IOC_PYTHON_INPUT"); raw != "" {
		return json.Unmarshal([]byte(raw), in)
	}
	file, err := os.Open("/exchange/input.json")
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	return decoder.Decode(in)
}

func probeClients(in input, dir string) error {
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

func ready() error {
	var in input
	if err := readInput(&in); err != nil {
		return err
	}
	return probeClients(in, "/exchange")
}

func probeClient(in input, exchange, key string) error {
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

func run(ctx context.Context) error {
	var in input
	if err := readInput(&in); err != nil {
		return err
	}
	if in.GatewayHost == "" {
		in.GatewayHost = "127.0.0.1"
	}
	if in.GatewayHost != "127.0.0.1" && !regexp.MustCompile("^ioc-gw-[a-f0-9]{16}$").MatchString(in.GatewayHost) {
		return errors.New("invalid gateway host")
	}
	var err error
	epoch := make([]byte, 16)
	if _, err = rand.Read(epoch); err != nil {
		return err
	}
	opts := plan.EnvoyOptions{LocalMaterial: true, Installation: in.Name, GatewayHost: in.GatewayHost, ListenerPort: in.Port, GatewayService: "gateway", OutputDirectory: "/tmp/material", Epoch: hex.EncodeToString(epoch)}
	for _, raw := range in.Settings {
		u, err := url.Parse(raw)
		if err != nil {
			return errors.New("invalid target")
		}
		if u.Hostname() == "host.docker.internal" {
			address, err := net.ResolveIPAddr("ip4", u.Hostname())
			if err != nil {
				return err
			}
			opts.HostGateway = address.IP.String()
			break
		}
	}
	p, err := build(in, opts)
	if err != nil {
		return err
	}
	output, err := material.MaterializeHTTPPlan(p, opts)
	if err != nil {
		return err
	}
	root := filepath.Join(opts.OutputDirectory, "generations", p.Generation)
	if err = os.Symlink(filepath.Join(root, "envoy"), "/tmp/envoy"); err != nil {
		return err
	}
	if err = os.Mkdir("/tmp/control", 0700); err != nil {
		return err
	}
	if err = clients("/exchange", root, in, p); err != nil {
		return err
	}
	state := runtimegate.State{Epoch: opts.Epoch, Generation: p.Generation}
	renew := func() error {
		state.Revision++
		state.ExpiresAt = time.Now().UTC().Add(20 * time.Second)
		if !state.ExpiresAt.Before(output.ExpiresAt) {
			return errors.New("restart required before certificate expiry")
		}
		return publish("/tmp/control/control.json", state)
	}
	if err = renew(); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/usr/local/bin/envoy", "-c", "/tmp/envoy/envoy.yaml", "--concurrency", "2", "--disable-hot-restart", "--log-level", "warning")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	failed := make(chan error, 1)
	if in.InternalPort != 0 {
		closeHandoffs, err := serveHandoffs(in, root, p.SourceSANs, state, failed)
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
			if err := renew(); err != nil {
				_ = cmd.Process.Kill()
				<-done
				return fmt.Errorf("activation renewal: %w", err)
			}
		}
	}
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--diagnose" {
		if err := diagnose(os.Stdout); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--ready" {
		if err := ready(); err != nil {
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
