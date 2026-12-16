// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cooperative

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

// Input declares the logical clients of a single cooperative workload.
type Input struct {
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

// Decode enforces the same input contract in the operator and entrypoint.
func Decode(raw []byte, in *Input) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(in); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("trailing cooperative input")
	}
	return in.validateSlots()
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Client certificates are exported to a host volume which may fold case.
// The MCP hostname also occupies a service slot in the HTTP planner.
func (in Input) validateSlots() error {
	seen := make(map[string]bool, len(in.Agents))
	for key := range in.Agents {
		folded := strings.ToLower(key)
		if !keyPattern.MatchString(key) || seen[folded] {
			return errors.New("invalid or case-conflicting agent key")
		}
		seen[folded] = true
	}
	if in.MCPHost != "" {
		host := strings.ToLower(in.MCPHost)
		if host == "gateway" || strings.HasPrefix(host, "client-") && seen[strings.TrimPrefix(host, "client-")] {
			return errors.New("conflicting MCP host")
		}
		if _, _, err := declaration.ParseWorkloadRef("compose:" + in.Name + "/service:" + in.MCPHost); err != nil {
			return errors.New("unsupported MCP host")
		}
	}
	return nil
}

// Use the HTTP planner's source slots as credential slots, not as inventory
// claims about host processes. No Docker discovery or workload adoption occurs.
func build(in Input, opts plan.EnvoyOptions) (plan.HTTPPlan, error) {
	if len(in.Agents) == 0 || in.Port < 1024 || in.Port > 65535 || (in.InternalPort != 0 && (in.InternalPort < 1024 || in.InternalPort > 65535 || in.InternalPort == in.Port)) {
		return plan.HTTPPlan{}, errors.New("invalid cooperative clients or listener")
	}
	if err := in.validateSlots(); err != nil {
		return plan.HTTPPlan{}, err
	}
	ids := declaration.IdentityConfig{MASID: in.MAS, ExternalDestinations: in.Providers}
	services := map[string]plan.ComposeService{"gateway": {}}
	for key, id := range in.Agents {
		slot := "client-" + key
		services[slot] = plan.ComposeService{Environment: in.Settings}
		ids.Workloads = append(ids.Workloads, declaration.WorkloadIdentity{Reference: "compose:" + in.Name + "/service:" + slot, Kind: declaration.AgentResource, AgentID: id})
	}
	for setting := range in.Settings {
		switch setting {
		case "OPENAI_BASE_URL", "AI_GATEWAY_BASE_URL", "MCP_SERVER_URL":
		default:
			return plan.HTTPPlan{}, errors.New("unsupported destination")
		}
	}
	if in.MCPHost != "" {
		services[in.MCPHost] = plan.ComposeService{}
		ids.Workloads = append(ids.Workloads, declaration.WorkloadIdentity{Reference: "compose:" + in.Name + "/service:" + in.MCPHost, Kind: declaration.MCPResource, MCPServerID: in.MCPID})
	}
	return plan.BuildHTTPPlan(ids, plan.ComposeModel{Name: in.Name, Services: services}, opts)
}

func clients(dir, root string, in Input, p plan.HTTPPlan) error {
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
	return artifactfs.AtomicJSON(filepath.Join(dir, "clients.json"), map[string]any{"port": in.Port, "internal_port": in.InternalPort, "host": in.GatewayHost, "routes": routes, "agents": in.Agents, "mas": in.MAS}, 0600)
}

// Generation owns the immutable routes and credentials for one Envoy process.
type Generation struct {
	Root    string
	Callers map[string]string
	state   runtimegate.State
	expires time.Time
}

const control = "/tmp/control/control.json"

func Prepare(in Input) (*Generation, error) {
	if in.GatewayHost == "" {
		in.GatewayHost = "127.0.0.1"
	}
	if in.GatewayHost != "127.0.0.1" && !regexp.MustCompile("^ioc-gw-[a-f0-9]{16}$").MatchString(in.GatewayHost) {
		return nil, errors.New("invalid gateway host")
	}
	var err error
	epoch := make([]byte, 16)
	if _, err = rand.Read(epoch); err != nil {
		return nil, err
	}
	opts := plan.EnvoyOptions{LocalMaterial: true, Installation: in.Name, GatewayHost: in.GatewayHost, ListenerPort: in.Port, GatewayService: "gateway", OutputDirectory: "/tmp/material", Epoch: hex.EncodeToString(epoch)}
	for _, raw := range in.Settings {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, errors.New("invalid target")
		}
		if u.Hostname() == "host.docker.internal" {
			address, err := net.ResolveIPAddr("ip4", u.Hostname())
			if err != nil {
				return nil, err
			}
			opts.HostGateway = address.IP.String()
			break
		}
	}
	p, err := build(in, opts)
	if err != nil {
		return nil, err
	}
	output, err := material.MaterializeHTTPPlan(p, opts)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(opts.OutputDirectory, "generations", p.Generation)
	if err = os.Symlink(filepath.Join(root, "envoy"), "/tmp/envoy"); err != nil {
		return nil, err
	}
	if err = os.Mkdir("/tmp/control", 0700); err != nil {
		return nil, err
	}
	if err = clients("/exchange", root, in, p); err != nil {
		return nil, err
	}

	callers := make(map[string]string, len(in.Agents))
	for key, id := range in.Agents {
		san := p.SourceSANs["client-"+key]
		if san == "" || callers[san] != "" {
			return nil, errors.New("missing or duplicate caller SAN")
		}
		callers[san] = id
	}
	return &Generation{Root: root, Callers: callers, state: runtimegate.State{Epoch: opts.Epoch, Generation: p.Generation}, expires: output.ExpiresAt}, nil
}

func (g *Generation) Gate() (*runtimegate.FileGate, error) {
	return runtimegate.NewFile(control, g.state.Epoch, g.state.Generation)
}

// Renew uses the same atomic publication as the Docker controller.
func (g *Generation) Renew() error {
	if err := g.state.RenewUntil(time.Now(), g.expires); err != nil {
		return err
	}
	return artifactfs.AtomicJSON(control, g.state, 0600)
}
