// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package configuration defines SHADi hosts and same-MAS route topology.
package configuration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type Host struct {
	Kind           string `json:"kind,omitempty"`
	CertificateURI string `json:"certificate_uri"`
	MASID          string `json:"mas_id"`
	AgentID        string `json:"agent_id"`
	LocalAgent     string `json:"local_agent"`
	DID            string `json:"did"`
	SLIMName       string `json:"slim_name"`
}

type Route struct {
	Source      string   `json:"source"`
	Destination string   `json:"destination"`
	Protocol    string   `json:"protocol,omitempty"`
	Tools       []string `json:"tools,omitempty"`
}

type Config struct {
	Activation *runtimegate.Reference `json:"activation,omitempty"`
	Hosts      []Host                 `json:"hosts"`
	Routes     []Route                `json:"routes"`
}

func ReadConfig(r io.Reader) (Config, error) {
	var c Config
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return c, fmt.Errorf("configuration must contain one JSON object")
	}
	return c, c.Validate()
}

func (c Config) Validate() error {
	for _, h := range c.Hosts {
		if !strings.HasPrefix(h.DID, "did:key:") || !ValidID(h.DID) {
			return fmt.Errorf("issued host requires its cryptographic DID")
		}
	}
	return c.ValidateTopology()
}

// ValidateTopology checks declared identities and discovered connections before
// cryptographic issuance. Missing DIDs represent unissued material, never a
// transport identity; Validate is mandatory for every runnable verifier config.
func (c Config) ValidateTopology() error {
	if len(c.Hosts) == 0 || len(c.Routes) == 0 {
		return fmt.Errorf("hosts and routes are required")
	}
	locals := map[string]Host{}
	identities := map[string]bool{}
	dids, names := map[string]string{}, map[string]string{}
	for _, h := range c.Hosts {
		u, err := url.Parse(h.CertificateURI)
		if err != nil || u.Scheme != "spiffe" || u.Host == "" || u.Path == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return fmt.Errorf("host requires a SPIFFE certificate URI")
		}
		if !ValidID(h.MASID) || !ValidID(h.AgentID) || !ValidID(h.LocalAgent) || h.DID != "" && (!strings.HasPrefix(h.DID, "did:key:") || !ValidID(h.DID)) {
			return fmt.Errorf("host requires MAS, agent, local identity and DID")
		}
		if h.Kind != "" && h.Kind != "agent" && h.Kind != "mcp_server" {
			return fmt.Errorf("invalid declared host resource kind")
		}
		parts := strings.Split(h.SLIMName, "/")
		if len(parts) != 3 {
			return fmt.Errorf("slim_name must be org/namespace/agent")
		}
		for _, p := range parts {
			if !ValidID(p) || strings.ContainsAny(p, "*?#") {
				return fmt.Errorf("invalid slim_name")
			}
		}
		if identities[h.CertificateURI] {
			return fmt.Errorf("duplicate physical host identity")
		}
		if previous, exists := locals[h.LocalAgent]; exists {
			// Replicas may share one declared logical transport identity only
			// when every logical field agrees. Each admitted physical instance
			// still presents a unique, generation-scoped certificate URI.
			previous.CertificateURI = h.CertificateURI
			if previous != h {
				return fmt.Errorf("conflicting replicated host identity")
			}
		}
		if alias, exists := dids[h.DID]; h.DID != "" && exists && alias != h.LocalAgent {
			return fmt.Errorf("DID belongs to a different logical host")
		}
		if alias, exists := names[h.SLIMName]; exists && alias != h.LocalAgent {
			return fmt.Errorf("SLIM name belongs to a different logical host")
		}
		locals[h.LocalAgent] = h
		identities[h.CertificateURI] = true
		if h.DID != "" {
			dids[h.DID] = h.LocalAgent
		}
		names[h.SLIMName] = h.LocalAgent
	}
	seen := map[[3]string]bool{}
	for _, r := range c.Routes {
		key := [3]string{r.Source, r.Destination, r.ProtocolName()}
		s, sok := locals[r.Source]
		d, dok := locals[r.Destination]
		if !sok || !dok || s.MASID != d.MASID || r.Source == r.Destination || seen[key] {
			return fmt.Errorf("routes require distinct same-MAS registered endpoints without duplicates")
		}
		if r.ProtocolName() != "a2a" && r.ProtocolName() != "mcp" || (r.ProtocolName() == "mcp") != (len(r.Tools) > 0) {
			return fmt.Errorf("MCP routes require an explicit tool allow-list; A2A routes cannot declare tools")
		}
		if s.Kind == "mcp_server" || r.ProtocolName() == "mcp" && d.Kind != "" && d.Kind != "mcp_server" || r.ProtocolName() == "a2a" && d.Kind == "mcp_server" {
			return fmt.Errorf("route protocol is incompatible with declared resource kinds")
		}
		tools := map[string]bool{}
		for _, tool := range r.Tools {
			if !ValidID(tool) || strings.ContainsAny(tool, "*?#/") || tools[tool] {
				return fmt.Errorf("invalid or duplicate MCP tool")
			}
			tools[tool] = true
		}
		seen[key] = true
	}
	return nil
}

func (r Route) ProtocolName() string {
	if r.Protocol == "" {
		return "a2a"
	}
	return r.Protocol
}

func ValidID(v string) bool {
	return v != "" && len(v) <= 256 && !strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}
