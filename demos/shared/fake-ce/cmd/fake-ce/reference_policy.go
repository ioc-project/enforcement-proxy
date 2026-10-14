package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
)

type rule struct {
	ID           string   `json:"id"`
	Effect       string   `json:"effect"`
	Reason       string   `json:"reason"`
	Sources      []string `json:"sources,omitempty"`
	Destinations []string `json:"destinations,omitempty"`
}
type policy struct {
	Rules        []rule        `json:"rules"`
	ContentRules []contentRule `json:"content_rules,omitempty"`
}

// Content rules are not applied by the identity layer. sessionEngine (oxp_session.go) evaluates them
// against the session context read from OXP and lists them in EnabledChecks.
type contentRule struct {
	ID           string   `json:"id"`
	Reason       string   `json:"reason"`
	Pattern      string   `json:"pattern"`
	Destinations []string `json:"destinations"`
}

func decodePolicy(r io.Reader) (policy, error) {
	var p policy
	d := json.NewDecoder(io.LimitReader(r, 65537))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return p, fmt.Errorf("policy must contain one JSON object")
	}
	if len(p.Rules) == 0 {
		return p, fmt.Errorf("at least one scoped rule required")
	}
	seen := map[string]bool{}
	for _, r := range p.Rules {
		if r.ID == "" || seen[r.ID] || r.Reason == "" || (r.Effect != "ALLOW" && r.Effect != "DENY") || (len(r.Sources) == 0 && len(r.Destinations) == 0) {
			return p, fmt.Errorf("invalid rule %q", r.ID)
		}
		seen[r.ID] = true
		for _, s := range append(append([]string{}, r.Sources...), r.Destinations...) {
			if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "*?[]") {
				return p, fmt.Errorf("rule %q requires literal identities", r.ID)
			}
		}
	}
	for _, r := range p.ContentRules {
		if r.ID == "" || seen[r.ID] || r.Reason == "" || r.Pattern == "" || len(r.Destinations) == 0 {
			return p, fmt.Errorf("invalid content rule %q", r.ID)
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return p, fmt.Errorf("content rule %q: %w", r.ID, err)
		}
		seen[r.ID] = true
	}
	return p, nil
}
func matches(values []string, value string) bool {
	if len(values) == 0 {
		return true
	}
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func (p policy) decide(r *cev1.EvaluateRequest) rule {
	var allow *rule
	for _, v := range p.Rules {
		if matches(v.Sources, r.SourceAgentId) && matches(v.Destinations, r.DestinationAgentId) {
			if v.Effect == "DENY" {
				return v
			}
			copy := v
			if allow == nil {
				allow = &copy
			}
		}
	}
	if allow != nil {
		return *allow
	}
	return rule{ID: "DEFAULT_DENY", Effect: "DENY", Reason: "Source and destination are outside approved NOA routes"}
}
func validID(s string, n int) bool {
	_, err := hex.DecodeString(s)
	return len(s) == n && err == nil && s == strings.ToLower(s) && s != strings.Repeat("0", n)
}
