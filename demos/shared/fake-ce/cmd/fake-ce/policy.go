package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Policies are demo-owned fixtures, not semantic CE implementations.
type contentPolicy struct {
	DenyRules []denyRule `json:"deny_rules"`
}

type denyRule struct {
	ID           string   `json:"id,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	Destinations []string `json:"destinations,omitempty"`
	ContainsAny  []string `json:"contains_any,omitempty"`
	Pattern      string   `json:"pattern,omitempty"`
	compiled     *regexp.Regexp
}

func loadContentPolicy(path string) (contentPolicy, error) {
	var policy contentPolicy
	file, err := os.Open(path)
	if err != nil {
		return policy, fmt.Errorf("open demo policy: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil {
		return policy, fmt.Errorf("decode demo policy: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return policy, fmt.Errorf("demo policy must contain one JSON object")
	}
	if policy.DenyRules == nil {
		return policy, fmt.Errorf("demo policy requires deny_rules (use [] for context-only evaluation)")
	}
	ids := make(map[string]bool)
	for index := range policy.DenyRules {
		rule := &policy.DenyRules[index]
		if rule.ID != "" {
			if ids[rule.ID] || strings.TrimSpace(rule.Reason) == "" {
				return policy, fmt.Errorf("deny rule %d requires a unique ID and reason", index)
			}
			ids[rule.ID] = true
		}
		if len(rule.ContainsAny) == 0 && rule.Pattern == "" {
			return policy, fmt.Errorf("deny rule %d has no matcher", index)
		}
		for _, value := range append(slices.Clone(rule.Destinations), rule.ContainsAny...) {
			if strings.TrimSpace(value) == "" {
				return policy, fmt.Errorf("deny rule %d contains an empty selector", index)
			}
		}
		if rule.Pattern != "" {
			rule.compiled, err = regexp.Compile(rule.Pattern)
			if err != nil {
				return policy, fmt.Errorf("deny rule %d pattern: %w", index, err)
			}
		}
	}
	return policy, nil
}

func (p contentPolicy) denies(destination, text string) bool {
	_, _, blocked := p.matchingRule(destination, text)
	return blocked
}

func (p contentPolicy) matchingRule(destination, text string) (string, string, bool) {
	for index, rule := range p.DenyRules {
		if len(rule.Destinations) > 0 && !slices.Contains(rule.Destinations, destination) {
			continue
		}
		matched := false
		for _, needle := range rule.ContainsAny {
			if strings.Contains(strings.ToLower(text), strings.ToLower(needle)) {
				matched = true
			}
		}
		if rule.compiled != nil && rule.compiled.MatchString(text) {
			matched = true
		}
		if matched {
			id, reason := rule.ID, rule.Reason
			if id == "" {
				id = fmt.Sprintf("DEMO_CONTENT_RULE_%d", index+1)
			}
			if reason == "" {
				reason = "matched deterministic demo content rule"
			}
			return id, reason, true
		}
	}
	return "", "", false
}
