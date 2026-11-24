// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package configuration defines the operator-owned HTTP provider IPC contract.
package configuration

import (
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

const Socket = "/run/provider/http.sock"

type Route struct {
	Path        string `json:"path"`
	URL         string `json:"url"`
	Destination string `json:"destination"`
}
type Config struct {
	MASID      string                 `json:"mas_id"`
	Source     string                 `json:"source"`
	Activation *runtimegate.Reference `json:"activation"`
	Routes     []Route                `json:"routes"`
}

func Read(r io.Reader) (Config, error) {
	var c Config
	d := json.NewDecoder(io.LimitReader(r, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	if d.Decode(new(any)) != io.EOF {
		return c, errors.New("one provider configuration required")
	}
	return c, c.Validate()
}
func (c Config) Validate() error {
	if strings.TrimSpace(c.MASID) == "" || strings.TrimSpace(c.Source) == "" || c.Activation == nil || len(c.Routes) == 0 {
		return errors.New("provider identity, activation and routes required")
	}
	seen := map[string]bool{}
	for _, r := range c.Routes {
		u, err := url.Parse(r.URL)
		if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || u.Path == "" || strings.ContainsAny(u.Path, "%\\") {
			return errors.New("provider requires an exact HTTP(S) endpoint")
		}
		if !strings.HasPrefix(r.Path, "/providers/") || strings.ContainsAny(r.Path, "%?#\\") || strings.Contains(r.Path, "..") || seen[r.Path] || strings.TrimSpace(r.Destination) == "" {
			return errors.New("invalid or duplicate provider route")
		}
		seen[r.Path] = true
	}
	return nil
}
