// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package configuration owns resolved deployment and canonical identity inputs.
package configuration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

// DockerSetup is the internal resolved installation plan, not an owner template
// or route table. Environment holds nonsecret interpolation constants; secrets
// stay in the original protected EnvFiles.
type DockerSetup struct {
	EnvoyTrustedIngressPeers map[string][]string         `json:"envoy_trusted_ingress_peers,omitempty"`
	OwnerEnvironmentFile     string                      `json:"owner_environment_file,omitempty"`
	Bootstrap                string                      `json:"bootstrap"`
	Version                  int                         `json:"version,omitempty"`
	Adapter                  string                      `json:"adapter,omitempty"`
	StateDirectory           string                      `json:"state_directory,omitempty"`
	Installation             string                      `json:"installation"`
	Project                  string                      `json:"project"`
	ProjectDirectory         string                      `json:"project_directory"`
	Files                    []string                    `json:"files"`
	EnvFiles                 []string                    `json:"env_files"`
	Environment              map[string]string           `json:"environment,omitempty"`
	IdentityFile             string                      `json:"identity_file"`
	IdentityProjection       map[string]string           `json:"identity_projection,omitempty"`
	IdentityReceipt          string                      `json:"identity_receipt,omitempty"`
	OutputDirectory          string                      `json:"output_directory"`
	GatewayService           string                      `json:"gateway_service"`
	GatewayHost              string                      `json:"gateway_host"`
	ListenerPort             int                         `json:"listener_port"`
	OpenShell                *planmodel.OpenShellOptions `json:"openshell,omitempty"`
	CFTimeout                time.Duration               `json:"cf_timeout,omitempty"`
}

func LoadDockerSetup(path string) (DockerSetup, error) {
	var config DockerSetup
	raw, err := os.ReadFile(path)
	if err != nil {
		return config, err
	}
	if err = contract.StrictJSON(raw, &config); err != nil {
		return config, fmt.Errorf("invalid Docker installation: %w", err)
	}
	return config, config.Validate()
}

func (c DockerSetup) Validate() error {
	if len(c.EnvoyTrustedIngressPeers) > 0 && c.Adapter != "envoy" {
		return errors.New("trusted Envoy ingress peers require Envoy")
	}
	if c.IdentityReceipt != "" && !contract.DeploymentPath(c.IdentityReceipt) {
		return errors.New("identity receipt path must be absolute and clean")
	}
	if len(c.IdentityProjection) != 0 && c.Adapter != "openshell" {
		return errors.New("identity projection requires OpenShell")
	}
	if c.OwnerEnvironmentFile != "" && !contract.DeploymentPath(c.OwnerEnvironmentFile) {
		return errors.New("owner environment path must be absolute and clean")
	}
	if c.CFTimeout < 0 {
		return errors.New("CF timeout must not be negative")
	}
	if c.Bootstrap != "posix" {
		return errors.New("explicit posix startup integration required")
	}
	if c.Version != 1 {
		return errors.New("unsupported setup version")
	}
	if c.Adapter != "envoy" && c.Adapter != "openshell" {
		return errors.New("unsupported adapter")
	}
	if c.Adapter == "openshell" {
		if c.OpenShell == nil {
			return errors.New("OpenShell gateway installation policy required")
		}
		if err := c.OpenShell.Validate(); err != nil {
			return err
		}
	} else if c.OpenShell != nil {
		return errors.New("OpenShell policy requires the Docker openshell adapter")
	}
	if c.StateDirectory != "" && (!filepath.IsAbs(c.StateDirectory) || filepath.Clean(c.StateDirectory) != c.StateDirectory || c.StateDirectory == "/") {
		return errors.New("state_directory must be an absolute clean directory")
	}
	if !declaration.ValidIdentity(c.Installation) || c.Project == "" || c.GatewayService == "" || c.GatewayHost == "" || len(c.Files) == 0 || c.ListenerPort < 1 || c.ListenerPort > 65535 {
		return errors.New("complete Docker installation configuration required")
	}
	for _, p := range append(append([]string{c.ProjectDirectory, c.IdentityFile, c.OutputDirectory}, c.Files...), c.EnvFiles...) {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
			return errors.New("installation paths must be absolute clean paths")
		}
	}
	if _, _, err := declaration.ParseWorkloadRef("compose:" + c.Project + "/service:" + c.GatewayService); err != nil {
		return err
	}
	return nil
}

// ProjectIdentity maps exact logical workload references onto an adapter's native
// deployment. Empty targets explicitly omit a routing-only caller. No ID, URL,
// display name or native sandbox UUID participates in this projection.
func (c DockerSetup) ProjectIdentity(ids declaration.IdentityConfig) (declaration.IdentityConfig, error) {
	if len(c.IdentityProjection) == 0 || len(ids.Workloads) == 0 {
		return ids, nil
	}
	if c.Adapter != "openshell" || len(c.IdentityProjection) != len(ids.Workloads) {
		return declaration.IdentityConfig{}, errors.New("identity projection must cover every declared workload")
	}
	projected := ids
	projected.Workloads = make([]declaration.WorkloadIdentity, 0, len(ids.Workloads))
	for _, item := range ids.Workloads {
		target, exists := c.IdentityProjection[item.Reference]
		platform, scope, err := declaration.ParseWorkloadRef(item.Reference)
		if !exists || err != nil || platform != "docker" || scope != c.Project {
			return declaration.IdentityConfig{}, errors.New("identity projection requires exact scoped source references")
		}
		if target == "" {
			continue
		}
		platform, scope, err = declaration.ParseWorkloadRef(target)
		if err != nil || platform != "docker" || scope != c.Project {
			return declaration.IdentityConfig{}, errors.New("identity projection requires exact scoped target references")
		}
		item.Reference = target
		projected.Workloads = append(projected.Workloads, item)
	}
	if len(projected.Workloads) == 0 {
		return declaration.IdentityConfig{}, errors.New("identity projection cannot omit every workload")
	}
	return projected, projected.Validate()
}

func boundedIdentityFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, declaration.MaxIdentityBytes+1))
	if err != nil || len(raw) > declaration.MaxIdentityBytes {
		return nil, errors.New("identity artifact unavailable or oversized")
	}
	return raw, nil
}

func (c DockerSetup) ReadIdentity() (declaration.IdentityConfig, error) {
	raw, err := boundedIdentityFile(c.IdentityFile)
	if err != nil {
		return declaration.IdentityConfig{}, errors.New("identity configuration unavailable")
	}
	ids, err := declaration.DecodeIdentity(strings.NewReader(string(raw)))
	if err != nil {
		return declaration.IdentityConfig{}, err
	}
	if c.IdentityReceipt == "" {
		return ids, nil
	}
	// The bootstrap receipt owns the identity and MAS outputs. External inputs
	// have no provisioning receipt and cannot overwrite this directory.
	receiptRaw, err := boundedIdentityFile(c.IdentityReceipt)
	if err != nil {
		return declaration.IdentityConfig{}, errors.New("owned identity receipt unavailable")
	}
	var fields map[string]json.RawMessage
	if contract.StrictJSON(receiptRaw, &fields) != nil {
		return declaration.IdentityConfig{}, errors.New("invalid owned identity receipt")
	}
	var version int
	var state, platform, scope, mas string
	var hashes map[string]string
	for name, output := range map[string]any{"version": &version, "state": &state, "platform": &platform, "scope": &scope, "mas_id": &mas, "artifact_hashes": &hashes} {
		if json.Unmarshal(fields[name], output) != nil {
			return declaration.IdentityConfig{}, errors.New("incomplete owned identity receipt")
		}
	}
	directory := filepath.Dir(c.IdentityReceipt)
	if version != 2 || state != "complete" || platform != "docker" || scope != c.Project || mas != ids.MASID || c.IdentityFile != filepath.Join(directory, "identities.json") {
		return declaration.IdentityConfig{}, errors.New("owned identity receipt does not match deployment")
	}
	for _, name := range []string{"identities.json", "mas-id"} {
		content := raw
		if name != "identities.json" {
			content, err = boundedIdentityFile(filepath.Join(directory, name))
			if err != nil {
				return declaration.IdentityConfig{}, errors.New("owned identity artifact unavailable")
			}
		}
		digest := sha256.Sum256(content)
		if hashes[name] != hex.EncodeToString(digest[:]) || name == "mas-id" && !slices.Equal(content, []byte(ids.MASID+"\n")) {
			return declaration.IdentityConfig{}, errors.New("owned identity artifact differs from provisioning receipt")
		}
	}
	return ids, nil
}
