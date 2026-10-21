// Package shadiverifier adapts authenticated sender gates to the shared CF core.
package shadiverifier

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
)

type Host struct {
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
	Hosts  []Host  `json:"hosts"`
	Routes []Route `json:"routes"`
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
	if len(c.Hosts) == 0 || len(c.Routes) == 0 {
		return fmt.Errorf("hosts and routes are required")
	}
	locals := map[string]Host{}
	identities, dids, names := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, h := range c.Hosts {
		u, err := url.Parse(h.CertificateURI)
		if err != nil || u.Scheme != "spiffe" || u.Host == "" || u.Path == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return fmt.Errorf("host requires a SPIFFE certificate URI")
		}
		if !validID(h.MASID) || !validID(h.AgentID) || !validID(h.LocalAgent) || !strings.HasPrefix(h.DID, "did:key:") || !validID(h.DID) {
			return fmt.Errorf("host requires MAS, agent, local identity and DID")
		}
		parts := strings.Split(h.SLIMName, "/")
		if len(parts) != 3 {
			return fmt.Errorf("slim_name must be org/namespace/agent")
		}
		for _, p := range parts {
			if !validID(p) || strings.ContainsAny(p, "*?#") {
				return fmt.Errorf("invalid slim_name")
			}
		}
		if _, exists := locals[h.LocalAgent]; exists || identities[h.CertificateURI] || dids[h.DID] || names[h.SLIMName] {
			return fmt.Errorf("duplicate host identity")
		}
		locals[h.LocalAgent] = h
		identities[h.CertificateURI], dids[h.DID], names[h.SLIMName] = true, true, true
	}
	seen := map[[3]string]bool{}
	for _, r := range c.Routes {
		key := [3]string{r.Source, r.Destination, r.protocol()}
		s, sok := locals[r.Source]
		d, dok := locals[r.Destination]
		if !sok || !dok || s.MASID != d.MASID || r.Source == r.Destination || seen[key] {
			return fmt.Errorf("routes require distinct same-MAS registered endpoints without duplicates")
		}
		if r.protocol() != "a2a" && r.protocol() != "mcp" || (r.protocol() == "mcp") != (len(r.Tools) > 0) {
			return fmt.Errorf("MCP routes require an explicit tool allow-list; A2A routes cannot declare tools")
		}
		tools := map[string]bool{}
		for _, tool := range r.Tools {
			if !validID(tool) || strings.ContainsAny(tool, "*?#/") || tools[tool] {
				return fmt.Errorf("invalid or duplicate MCP tool")
			}
			tools[tool] = true
		}
		seen[key] = true
	}
	return nil
}

func (r Route) protocol() string {
	if r.Protocol == "" {
		return "a2a"
	}
	return r.Protocol
}
