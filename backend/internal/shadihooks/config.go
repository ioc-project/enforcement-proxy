// Package shadihooks adapts authenticated endpoint gates to the shared CF core.
package shadihooks

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
)

type Bridge struct {
	CertificateURI string `json:"certificate_uri"`
	MASID          string `json:"mas_id"`
	AgentID        string `json:"agent_id"`
	LocalAgent     string `json:"local_agent"`
	DID            string `json:"did"`
	SLIMName       string `json:"slim_name"`
}

type Route struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

type Config struct {
	Bridges []Bridge `json:"bridges"`
	Routes  []Route  `json:"routes"`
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
	if len(c.Bridges) == 0 || len(c.Routes) == 0 {
		return fmt.Errorf("bridges and routes are required")
	}
	locals := map[string]Bridge{}
	identities := map[string]bool{}
	dids := map[string]bool{}
	for _, b := range c.Bridges {
		u, err := url.Parse(b.CertificateURI)
		if err != nil || u.Scheme != "spiffe" || u.Host == "" || u.Path == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return fmt.Errorf("bridge requires a SPIFFE certificate URI")
		}
		if strings.TrimSpace(b.MASID) == "" || strings.TrimSpace(b.AgentID) == "" || strings.TrimSpace(b.LocalAgent) == "" || !strings.HasPrefix(b.DID, "did:key:") {
			return fmt.Errorf("bridge requires MAS, agent, local_agent and DID")
		}
		parts := strings.Split(b.SLIMName, "/")
		if len(parts) != 3 {
			return fmt.Errorf("slim_name must be org/namespace/agent")
		}
		for _, p := range parts {
			if p == "" || strings.ContainsAny(p, " *?#\t\r\n") {
				return fmt.Errorf("invalid slim_name")
			}
		}
		if _, exists := locals[b.LocalAgent]; exists || identities[b.CertificateURI] || dids[b.DID] {
			return fmt.Errorf("duplicate bridge identity")
		}
		locals[b.LocalAgent] = b
		identities[b.CertificateURI], dids[b.DID] = true, true
	}
	seen := map[Route]bool{}
	for _, route := range c.Routes {
		s, sok := locals[route.Source]
		d, dok := locals[route.Destination]
		if !sok || !dok || s.MASID != d.MASID || seen[route] {
			return fmt.Errorf("routes require distinct, same-MAS registered endpoints and no duplicates")
		}
		if route.Source == route.Destination {
			return fmt.Errorf("self routes are not supported")
		}
		seen[route] = true
	}
	return nil
}
