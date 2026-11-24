// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package plan compiles normalized deployments into adapter and startup artifacts.
package plan

import (
	"encoding/json"
	"slices"
)

// ComposeModel is read from Compose's normalized model. Only supported connection
// settings are consumed; unrelated environments must never enter plan artifacts.
type ComposeModel struct {
	Name     string                              `json:"name"`
	Services map[string]ComposeService           `json:"services"`
	Networks map[string]ComposeNetworkDefinition `json:"networks,omitempty"`
}

type ComposeNetworkDefinition struct {
	Name       string            `json:"name,omitempty"`
	Driver     string            `json:"driver,omitempty"`
	Internal   bool              `json:"internal,omitempty"`
	EnableIPv6 bool              `json:"enable_ipv6"`
	DriverOpts map[string]string `json:"driver_opts,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
}

type ComposeHealthcheck struct {
	Test    []string `json:"test,omitempty"`
	Disable bool     `json:"disable,omitempty"`
}

type ComposeService struct {
	// Native path metadata contains file references only, never env-file values.
	NativePathsResolved bool              `json:"-"`
	NativeVolumes       []json.RawMessage `json:"-"`
	EnvFiles            []json.RawMessage `json:"env_file,omitempty"`
	LabelFiles          []string          `json:"label_file,omitempty"`

	Privileged    bool                         `json:"privileged,omitempty"`
	CapAdd        []string                     `json:"cap_add,omitempty"`
	PIDMode       string                       `json:"pid,omitempty"`
	IPCMode       string                       `json:"ipc,omitempty"`
	SecurityOpt   []string                     `json:"security_opt,omitempty"`
	CapDrop       []string                     `json:"cap_drop,omitempty"`
	Unsupported   []string                     `json:"-"`
	Tmpfs         []string                     `json:"tmpfs,omitempty"`
	Healthcheck   *ComposeHealthcheck          `json:"healthcheck,omitempty"`
	Image         string                       `json:"image"`
	ImageID       string                       `json:"-"`
	ImagePlatform string                       `json:"-"`
	Platform      string                       `json:"platform,omitempty"`
	Entrypoint    []string                     `json:"entrypoint"`
	Command       []string                     `json:"command"`
	Scale         *int                         `json:"scale,omitempty"`
	Deploy        ComposeDeploy                `json:"deploy,omitempty"`
	Networks      map[string]ComposeNetwork    `json:"networks,omitempty"`
	DependsOn     map[string]ComposeDependency `json:"depends_on,omitempty"`
	ContainerName string                       `json:"container_name,omitempty"`
	Ports         []json.RawMessage            `json:"ports,omitempty"`
	Environment   map[string]string            `json:"environment"`
	NetworkMode   string                       `json:"network_mode"`
	Volumes       []VolumeMount                `json:"volumes,omitempty"`
}

type ComposeDeploy struct {
	Replicas *int `json:"replicas,omitempty"`
}

type ComposeNetwork struct {
	IPv4Address string   `json:"ipv4_address,omitempty"`
	IPv6Address string   `json:"ipv6_address,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
}

type ComposeDependency struct {
	Condition string `json:"condition,omitempty"`
	Required  *bool  `json:"required,omitempty"`
	Restart   bool   `json:"restart,omitempty"`
}

type VolumeMount struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
}

type WorkloadOverride struct {
	Environment map[string]string `json:"environment,omitempty"`
	Volumes     []VolumeMount     `json:"volumes,omitempty"`
}

// Preserve unknown normalized Compose fields so this adapter can reject rather
// than silently discard unsupported runtime/security/storage semantics.
func (s *ComposeService) UnmarshalJSON(raw []byte) error {
	type plain ComposeService
	var p plain
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	*s = ComposeService(p)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if value, ok := fields["volumes"]; ok {
		if err := json.Unmarshal(value, &s.NativeVolumes); err != nil {
			return err
		}
	}
	allowed := []string{"image", "entrypoint", "command", "environment", "healthcheck", "scale", "deploy", "networks", "depends_on", "profiles", "build", "pull_policy", "ports", "platform"}
	for key := range fields {
		if !slices.Contains(allowed, key) {
			s.Unsupported = append(s.Unsupported, key)
		}
	}
	slices.Sort(s.Unsupported)
	if value, ok := fields["deploy"]; ok {
		var deploy map[string]json.RawMessage
		if err := json.Unmarshal(value, &deploy); err != nil {
			return err
		}
		for key := range deploy {
			if key != "replicas" {
				s.Unsupported = append(s.Unsupported, "deploy."+key)
			}
		}
	}
	if value, ok := fields["networks"]; ok {
		var networks map[string]map[string]json.RawMessage
		if err := json.Unmarshal(value, &networks); err != nil {
			return err
		}
		for _, network := range networks {
			for key := range network {
				if key != "ipv4_address" && key != "ipv6_address" && key != "aliases" {
					s.Unsupported = append(s.Unsupported, "networks."+key)
				}
			}
		}
	}
	return nil
}
