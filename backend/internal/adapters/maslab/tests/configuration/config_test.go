// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package configuration_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
)

func TestStrictConfiguration(t *testing.T) {
	raw, _ := json.Marshal(support.Config())
	if _, err := maslab.ReadConfig(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{string(raw) + `{}`, `{"unknown":true}`, `{"mas_id":"mas"}`} {
		if _, err := maslab.ReadConfig(strings.NewReader(input)); err == nil {
			t.Fatalf("invalid document accepted: %s", input)
		}
	}
	for name, mutate := range map[string]func(*maslab.Config){
		"empty MAS":              func(c *maslab.Config) { c.MASID = "" },
		"invalid ID":             func(c *maslab.Config) { c.Identities[0].ID = "space in ID" },
		"duplicate identity":     func(c *maslab.Config) { c.Identities = append(c.Identities, c.Identities[0]) },
		"duplicate canonical ID": func(c *maslab.Config) { c.Identities[1].ID = c.Identities[0].ID },
		"unbound source":         func(c *maslab.Config) { c.Identities[0].CertificateURI = "" },
		"non SPIFFE URI":         func(c *maslab.Config) { c.Identities[0].CertificateURI = "https://example/sender" },
		"URI query":              func(c *maslab.Config) { c.Identities[0].CertificateURI += "?other=1" },
		"duplicate certificate":  func(c *maslab.Config) { c.Identities[1].CertificateURI = c.Identities[0].CertificateURI },
		"unknown source":         func(c *maslab.Config) { c.Routes[0].Source = "unknown" },
		"unknown destination":    func(c *maslab.Config) { c.Routes[0].Destination = "unknown" },
		"self route":             func(c *maslab.Config) { c.Routes[0].Destination = "sender" },
		"unknown kind":           func(c *maslab.Config) { c.Routes[0].Kind = "rewrite" },
		"duplicate route":        func(c *maslab.Config) { c.Routes = append(c.Routes, c.Routes[0]) },
		"tool missing":           func(c *maslab.Config) { c.Routes[2].Tool = "" },
		"tool on delegation":     func(c *maslab.Config) { c.Routes[0].Tool = "write" },
	} {
		t.Run(name, func(t *testing.T) {
			c := support.Config()
			mutate(&c)
			if c.Validate() == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestHandlerRequiresBoundedFailClosedDependencies(t *testing.T) {
	valid := mediation.Service{CF: support.Client(nil), Store: new(support.Records)}
	for _, mutate := range []func(*mediation.Service){
		func(c *mediation.Service) { c.CF = nil },
		func(c *mediation.Service) { c.Store = nil },
		func(c *mediation.Service) { c.FailurePosture = mediation.FailOpen },
		func(c *mediation.Service) { c.FailurePosture = "unknown" },
	} {
		c := valid
		mutate(&c)
		if _, err := maslab.NewHandler(support.Config(), c, time.Second); err == nil {
			t.Fatal("invalid dependencies accepted")
		}
	}
	for _, timeout := range []time.Duration{0, -1, 2 * time.Minute} {
		if _, err := maslab.NewHandler(support.Config(), valid, timeout); err == nil {
			t.Fatal("unbounded timeout accepted")
		}
	}
	if _, err := maslab.NewHandler(support.Config(), valid, time.Second, maslab.Dependencies{}, maslab.Dependencies{}); err == nil {
		t.Fatal("multiple dependency bundles accepted")
	}
}
