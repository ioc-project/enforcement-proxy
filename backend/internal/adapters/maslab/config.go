// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package maslab adapts cooperative native MasLab hooks to the shared mediation core.
package maslab

import (
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Identity struct {
	Name           string `json:"name"`
	ID             string `json:"id"`
	CertificateURI string `json:"certificate_uri,omitempty"`
}

type Route struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Kind        string `json:"kind"`
	Transport   string `json:"transport"`
	Tool        string `json:"tool,omitempty"`
}

type Config struct {
	MASID      string     `json:"mas_id"`
	Identities []Identity `json:"identities"`
	Routes     []Route    `json:"routes"`
}

func ReadConfig(r io.Reader) (Config, error) {
	var c Config
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return c, errors.New("configuration requires one JSON object")
	}
	return c, c.Validate()
}

func validID(s string) bool {
	if s == "" || !utf8.ValidString(s) || len(s) > 256 {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	})
}

func (c Config) Validate() error {
	if !validID(c.MASID) || len(c.Identities) == 0 || len(c.Routes) == 0 {
		return errors.New("MAS identity, identities and routes required")
	}
	names, ids, certs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	authenticated := map[string]bool{}
	for _, i := range c.Identities {
		if !validID(i.Name) || !validID(i.ID) || names[i.Name] || ids[i.ID] {
			return errors.New("invalid or duplicate identity")
		}
		names[i.Name], ids[i.ID] = true, true
		if i.CertificateURI != "" {
			u, err := url.Parse(i.CertificateURI)
			if err != nil || u.Scheme != "spiffe" || u.Host == "" || u.Path == "" ||
				u.RawQuery != "" || u.Fragment != "" || u.User != nil || certs[i.CertificateURI] {
				return errors.New("unique SPIFFE certificate URI required")
			}
			certs[i.CertificateURI] = true
			authenticated[i.Name] = true
		}
	}
	seen := map[Route]bool{}
	for _, r := range c.Routes {
		if !names[r.Source] || !names[r.Destination] || r.Source == r.Destination || seen[r] {
			return errors.New("invalid or duplicate route")
		}
		if !authenticated[r.Source] {
			return errors.New("route source requires a configured certificate URI")
		}
		if r.Kind != "delegation" && r.Kind != "tool" && r.Kind != "release" {
			return errors.New("unsupported route kind")
		}
		if !validOperationTransport(r.Kind, r.Transport) {
			return errors.New("delegation/release require http; tools require http or stdio")
		}
		if (r.Kind == "tool" && !validID(r.Tool)) || (r.Kind != "tool" && r.Tool != "") {
			return errors.New("only tool routes require an exact tool name")
		}
		seen[r] = true
	}
	return nil
}

func validOperationTransport(kind, transport string) bool {
	return transport == "http" || (kind == "tool" && transport == "stdio")
}
