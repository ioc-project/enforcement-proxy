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
	for index := range policy.DenyRules {
		rule := &policy.DenyRules[index]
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
	for _, rule := range p.DenyRules {
		if len(rule.Destinations) > 0 && !slices.Contains(rule.Destinations, destination) {
			continue
		}
		for _, needle := range rule.ContainsAny {
			if strings.Contains(strings.ToLower(text), strings.ToLower(needle)) {
				return true
			}
		}
		if rule.compiled != nil && rule.compiled.MatchString(text) {
			return true
		}
	}
	return false
}
