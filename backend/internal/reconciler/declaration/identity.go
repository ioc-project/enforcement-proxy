// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package declaration validates canonical identity input and binds exact workload owners.
// It does not discover or validate identities through a CFN registry.
package declaration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

type ResourceKind string

const (
	AgentResource    ResourceKind = "agent"
	MCPResource      ResourceKind = "mcp_server"
	MaxIdentityBytes              = 1024 * 1024
)

type IdentityConfig struct {
	Workspace            string             `json:"workspace"`
	MASID                string             `json:"mas_id"`
	Workloads            []WorkloadIdentity `json:"workloads"`
	ExternalDestinations []ExternalIdentity `json:"external_destinations,omitempty"`
}

// ExternalIdentity binds a supported provider setting to its declared canonical
// destination ID. It is never a source workload or a registry URL/name lookup.
type ExternalIdentity struct {
	Setting string `json:"setting"`
	AgentID string `json:"agent_id"`
}

type WorkloadIdentity struct {
	Reference   string            `json:"workload_ref"`
	Kind        ResourceKind      `json:"kind"`
	AgentID     string            `json:"agent_id,omitempty"`
	MCPServerID string            `json:"mcp_server_id,omitempty"`
	AgentIDs    map[string]string `json:"agent_ids,omitempty"`
}

// DecodeIdentity accepts exactly one strict YAML/JSON document. Parser diagnostics
// deliberately omit raw input, which may contain an accidentally supplied secret.
func DecodeIdentity(reader io.Reader) (IdentityConfig, error) {
	if reader == nil {
		return IdentityConfig{}, errors.New("identity input reader is required")
	}
	raw, err := io.ReadAll(io.LimitReader(reader, MaxIdentityBytes+1))
	if err != nil {
		return IdentityConfig{}, fmt.Errorf("read identity configuration: %w", err)
	}
	if len(raw) > MaxIdentityBytes {
		return IdentityConfig{}, errors.New("identity configuration exceeds 1 MiB")
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(raw)))
	var document, extra yaml.Node
	if err := decoder.Decode(&document); err != nil || len(document.Content) != 1 {
		return IdentityConfig{}, errors.New("identity configuration must contain one YAML or JSON object")
	}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return IdentityConfig{}, errors.New("identity configuration must contain exactly one document")
	}
	fields, err := identityFields(document.Content[0], "workspace", "mas_id", "workloads", "external_destinations")
	if err != nil {
		return IdentityConfig{}, err
	}
	config := IdentityConfig{Workspace: "default"}
	if field, ok := fields["workspace"]; ok {
		if config.Workspace, err = identityString(field); err != nil {
			return IdentityConfig{}, err
		}
		if config.Workspace != "default" {
			return IdentityConfig{}, errors.New("workspace must be default")
		}
	}
	if config.MASID, err = identityString(fields["mas_id"]); err != nil {
		return IdentityConfig{}, err
	}
	workloads := fields["workloads"]
	if workloads == nil || workloads.Kind != yaml.SequenceNode {
		return IdentityConfig{}, errors.New("identity workloads must be an explicit array")
	}
	config.Workloads = make([]WorkloadIdentity, 0, len(workloads.Content))
	for _, node := range workloads.Content {
		fields, err := identityFields(node, "workload_ref", "kind", "agent_id", "mcp_server_id", "agent_ids")
		if err != nil {
			return IdentityConfig{}, err
		}
		var item WorkloadIdentity
		if item.Reference, err = identityString(fields["workload_ref"]); err != nil {
			return IdentityConfig{}, err
		}
		kind, err := identityString(fields["kind"])
		if err != nil {
			return IdentityConfig{}, err
		}
		item.Kind = ResourceKind(kind)
		if fields["agent_id"] != nil && fields["mcp_server_id"] != nil {
			return IdentityConfig{}, errors.New("agent_id and mcp_server_id are mutually exclusive")
		}
		if field, ok := fields["agent_id"]; ok {
			if item.AgentID, err = identityString(field); err != nil {
				return IdentityConfig{}, err
			}
		}
		if field, ok := fields["mcp_server_id"]; ok {
			if item.MCPServerID, err = identityString(field); err != nil {
				return IdentityConfig{}, err
			}
		}
		if field, ok := fields["agent_ids"]; ok {
			if field.Kind != yaml.MappingNode || fields["agent_id"] != nil || fields["mcp_server_id"] != nil {
				return IdentityConfig{}, errors.New("agent_ids requires an exclusive logical agent mapping")
			}
			item.AgentIDs = make(map[string]string)
			for j := 0; j < len(field.Content); j += 2 {
				key, err := identityString(field.Content[j])
				if err != nil {
					return IdentityConfig{}, err
				}
				if _, exists := item.AgentIDs[key]; exists {
					return IdentityConfig{}, errors.New("duplicate logical agent key")
				}
				item.AgentIDs[key], err = identityString(field.Content[j+1])
				if err != nil {
					return IdentityConfig{}, err
				}
			}
		}
		config.Workloads = append(config.Workloads, item)
	}
	if external, ok := fields["external_destinations"]; ok {
		if external.Kind != yaml.SequenceNode {
			return IdentityConfig{}, errors.New("external_destinations must be an array")
		}
		for _, node := range external.Content {
			values, err := identityFields(node, "setting", "agent_id")
			if err != nil {
				return IdentityConfig{}, err
			}
			setting, err := identityString(values["setting"])
			if err != nil {
				return IdentityConfig{}, err
			}
			id, err := identityString(values["agent_id"])
			if err != nil {
				return IdentityConfig{}, err
			}
			config.ExternalDestinations = append(config.ExternalDestinations, ExternalIdentity{Setting: setting, AgentID: id})
		}
	}
	if err := config.Validate(); err != nil {
		return IdentityConfig{}, err
	}
	return config, nil
}

func identityFields(node *yaml.Node, allowed ...string) (map[string]*yaml.Node, error) {
	if node.Kind != yaml.MappingNode {
		return nil, errors.New("identity configuration requires objects")
	}
	fields := make(map[string]*yaml.Node, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Tag != "!!str" || !slices.Contains(allowed, key.Value) {
			return nil, errors.New("identity configuration contains an unknown field")
		}
		if _, exists := fields[key.Value]; exists {
			return nil, errors.New("identity configuration contains duplicate fields")
		}
		fields[key.Value] = node.Content[i+1]
	}
	return fields, nil
}

func identityString(node *yaml.Node) (string, error) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
		return "", errors.New("identity fields must be explicit strings")
	}
	return node.Value, nil
}

func ValidIdentity(value string) bool {
	return value != "" && value == strings.TrimSpace(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

// Validate checks declarations, not registry existence, membership or runtime trust.
func (config IdentityConfig) Validate() error {
	return config.validate(false)
}

// ValidatePythonDeployment permits per-interaction slots only on the cooperative
// gateway path. Standard Istio and OpenShell admission still require one caller.
func (config IdentityConfig) ValidatePythonDeployment() error {
	return config.validate(true)
}

func (config IdentityConfig) validate(pythonDeployment bool) error {
	if config.Workspace != "" && config.Workspace != "default" {
		return errors.New("workspace must be default")
	}
	if !ValidIdentity(config.MASID) {
		return errors.New("mas_id must be a nonempty unpadded identifier")
	}
	if config.Workloads == nil {
		return errors.New("workloads must be explicit, including for removal")
	}
	references := map[string]bool{}
	identities := map[string]bool{}
	for i, item := range config.Workloads {
		platform, _, err := ParseWorkloadRef(item.Reference)
		if err != nil {
			return fmt.Errorf("workloads[%d]: %w", i, err)
		}
		if references[item.Reference] {
			return fmt.Errorf("workloads[%d]: duplicate workload reference", i)
		}
		references[item.Reference] = true
		if item.AgentIDs != nil {
			kube := pythonDeployment && platform == "kubernetes" && strings.Contains(item.Reference, "/Deployment:")
			compose := !pythonDeployment && platform == "docker" && len(item.AgentIDs) >= 2
			if (!kube && !compose) || item.Kind != AgentResource || len(item.AgentIDs) == 0 || item.AgentID != "" || item.MCPServerID != "" {
				return fmt.Errorf("workloads[%d]: agent_ids requires supported logical agent slots", i)
			}
			for name, id := range item.AgentIDs {
				key := string(AgentResource) + "\x00" + id
				if !agentKeyPattern.MatchString(name) || !ValidIdentity(id) || identities[key] {
					return fmt.Errorf("workloads[%d]: invalid logical agent key or conflicting identity", i)
				}
				identities[key] = true
			}
			continue
		}
		id := item.AgentID
		switch item.Kind {
		case AgentResource:
			if item.MCPServerID != "" {
				return fmt.Errorf("workloads[%d]: agent cannot declare mcp_server_id", i)
			}
		case MCPResource:
			if item.AgentID != "" {
				return fmt.Errorf("workloads[%d]: MCP server cannot declare agent_id", i)
			}
			id = item.MCPServerID
		default:
			return fmt.Errorf("workloads[%d]: unsupported resource kind", i)
		}
		if !ValidIdentity(id) {
			return fmt.Errorf("workloads[%d]: canonical member ID is required", i)
		}
		key := string(item.Kind) + "\x00" + id
		if identities[key] {
			return fmt.Errorf("workloads[%d]: independent workloads claim the same logical identity", i)
		}
		identities[key] = true
	}
	settings := map[string]bool{}
	for _, external := range config.ExternalDestinations {
		if external.Setting != "AI_GATEWAY_BASE_URL" && external.Setting != "OPENAI_BASE_URL" {
			return errors.New("unsupported external provider setting")
		}
		key := string(AgentResource) + "\x00" + external.AgentID
		if !ValidIdentity(external.AgentID) || identities[key] || settings[external.Setting] {
			return errors.New("external provider identity is missing or conflicts with another declaration")
		}
		identities[key], settings[external.Setting] = true, true
	}
	return nil
}

// HasSharedAgents identifies declarations that require a per-interaction source.
func (config IdentityConfig) HasSharedAgents() bool {
	for _, item := range config.Workloads {
		if item.AgentIDs != nil {
			return true
		}
	}
	return false
}

var agentKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

var workloadRefPattern = regexp.MustCompile(`^(compose|kubernetes):([a-zA-Z0-9_.-]+)/([a-zA-Z0-9_.-]+):([a-zA-Z0-9_.-]+)$`)

func ParseWorkloadRef(ref string) (platform, owner string, err error) {
	parts := workloadRefPattern.FindStringSubmatch(ref)
	if len(parts) == 0 || (parts[1] == "compose" && parts[3] != "service") {
		return "", "", errors.New("workload_ref must select an exact scoped platform workload")
	}
	platform = parts[1]
	if platform == "compose" {
		platform = "docker"
	}
	return platform, parts[2], nil
}

// Revision hashes normalized declarations, independent of entry order. It is not
// an activation receipt: platform ownership and applied state are separate inputs.
func (config IdentityConfig) Revision() (string, error) {
	if err := config.Validate(); err != nil {
		return "", err
	}
	config.Workspace = "default"
	config.Workloads = slices.Clone(config.Workloads)
	slices.SortFunc(config.Workloads, func(a, b WorkloadIdentity) int { return strings.Compare(a.Reference, b.Reference) })
	config.ExternalDestinations = slices.Clone(config.ExternalDestinations)
	slices.SortFunc(config.ExternalDestinations, func(a, b ExternalIdentity) int { return strings.Compare(a.Setting, b.Setting) })
	raw, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
