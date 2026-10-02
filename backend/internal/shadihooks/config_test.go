package shadihooks

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOperatorConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Config)
	}{
		{"duplicate certificate", func(c *Config) { c.Bridges[1].CertificateURI = c.Bridges[0].CertificateURI }},
		{"duplicate DID", func(c *Config) { c.Bridges[1].DID = c.Bridges[0].DID }},
		{"duplicate local identity", func(c *Config) { c.Bridges[1].LocalAgent = c.Bridges[0].LocalAgent }},
		{"non SPIFFE identity", func(c *Config) { c.Bridges[0].CertificateURI = "https://demo/a" }},
		{"missing MAS", func(c *Config) { c.Bridges[0].MASID = "" }},
		{"unknown peer", func(c *Config) { c.Routes[0].Destination = "missing" }},
		{"cross MAS", func(c *Config) { c.Bridges[1].MASID = "another" }},
		{"self route", func(c *Config) { c.Routes[0].Destination = "a" }},
		{"duplicate route", func(c *Config) { c.Routes = append(c.Routes, c.Routes[0]) }},
		{"invalid SLIM name", func(c *Config) { c.Bridges[0].SLIMName = "demo/*/a" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config()
			tc.edit(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
	valid, _ := json.Marshal(config())
	if _, err := ReadConfig(strings.NewReader(string(valid))); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{string(valid) + "{}", `{"unknown":true}`, "null"} {
		if _, err := ReadConfig(strings.NewReader(input)); err == nil {
			t.Fatal("invalid configuration document accepted")
		}
	}
}
