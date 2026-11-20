// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package configuration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/environment"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

// DockerDeploymentManifest is a private launcher enrollment receipt, not an
// owner-authored adapter template. It captures native Compose context and paths;
// owner settings remain in the original literal environment and identity files.
type DockerDeploymentManifest struct {
	Version        int                       `json:"version"`
	StateDirectory string                    `json:"state_directory"`
	Deployments    []DockerDeploymentContext `json:"deployments"`
}

type DockerDeploymentContext struct {
	EnvoyTrustedIngressPeers map[string][]string `json:"envoy_trusted_ingress_peers,omitempty"`
	Version                  int                 `json:"version"`
	Installation             string              `json:"installation"`
	Project                  string              `json:"project"`
	ProjectDirectory         string              `json:"project_directory"`
	InvocationDirectory      string              `json:"invocation_directory,omitempty"`
	Files                    []string            `json:"files"`
	EnvFiles                 []string            `json:"env_files"`
	EnvironmentFile          string              `json:"environment_file"`
	IdentityFile             string              `json:"identity_file"`
	OutputDirectory          string              `json:"output_directory"`
}

var ErrDeploymentContext = errors.New("invalid native Compose enrollment context")

func (d DockerDeploymentContext) Validate(stateDirectory string) error {
	if d.Version != 1 || !contract.Component(d.Installation) || filepath.Base(d.OutputDirectory) != d.Installation || len(d.Files) < 2 || !contract.ServiceName(d.Project) {
		return ErrDeploymentContext
	}
	paths := append([]string{d.ProjectDirectory, d.EnvironmentFile, d.IdentityFile, d.OutputDirectory}, d.Files...)
	paths = append(paths, d.EnvFiles...)
	if d.InvocationDirectory != "" {
		paths = append(paths, d.InvocationDirectory)
	}
	for _, path := range paths {
		if !contract.DeploymentPath(path) {
			return ErrDeploymentContext
		}
	}
	installationRoot := filepath.Join(filepath.Dir(stateDirectory), "installations")
	if d.OutputDirectory == installationRoot || !contract.PathContains(installationRoot, d.OutputDirectory) {
		return ErrDeploymentContext
	}
	return nil
}

func (d DockerDeploymentContext) Compile(stateDirectory string) (DockerSetup, error) {
	if err := d.Validate(stateDirectory); err != nil {
		return DockerSetup{}, err
	}
	values, err := environment.Load(d.EnvironmentFile)
	if err != nil {
		return DockerSetup{}, environment.ErrInvalid
	}
	adapter := values["RUNTIME_ADAPTER"]
	if adapter != "envoy" && adapter != "shadi" && adapter != "openshell" {
		return DockerSetup{}, environment.ErrInvalid
	}
	installation := d.Installation
	if value := values["RUNTIME_INSTALLATION_ID"]; value != "" {
		installation = value
	}
	if !contract.Component(installation) {
		return DockerSetup{}, environment.ErrInvalid
	}
	identity := d.IdentityFile
	if value := values["RUNTIME_IDENTITY_FILE"]; value != "" {
		identity = resolveDeploymentPath(filepath.Dir(d.EnvironmentFile), value)
		if !contract.DeploymentPath(identity) {
			return DockerSetup{}, environment.ErrInvalid
		}
	}
	project := d.Project
	if value, present := values["COMPOSE_PROJECT_NAME"]; present {
		if !contract.ServiceName(value) {
			return DockerSetup{}, environment.ErrInvalid
		}
		project = value
	}
	invocation := d.InvocationDirectory
	if invocation == "" {
		invocation = d.ProjectDirectory
	}
	files := append([]string{}, d.Files...)
	recipe := files[len(files)-1]
	if value, present := values["COMPOSE_FILE"]; present {
		separator := string(os.PathListSeparator)
		if value := values["COMPOSE_PATH_SEPARATOR"]; value != "" {
			separator = value
		}
		if len(separator) != 1 {
			return DockerSetup{}, environment.ErrInvalid
		}
		files, err = deploymentPathList(invocation, value, separator)
		if err != nil {
			return DockerSetup{}, environment.ErrInvalid
		}
	}
	// The captured reusable runtime recipe is fixed installation policy, never
	// replaced by owner environment edits and never merged more than once.
	selected := make([]string, 0, len(files)+1)
	for _, file := range files {
		if file != recipe {
			selected = append(selected, file)
		}
	}
	if len(selected) == 0 {
		return DockerSetup{}, environment.ErrInvalid
	}
	files = append(selected, recipe)
	envFiles := append([]string{}, d.EnvFiles...)
	if value, present := values["COMPOSE_ENV_FILES"]; present {
		if value == "" {
			envFiles = nil
		} else {
			envFiles, err = deploymentPathList(invocation, value, ",")
			if err != nil {
				return DockerSetup{}, environment.ErrInvalid
			}
		}
	}
	selected = nil
	for _, file := range envFiles {
		if file != d.EnvironmentFile {
			selected = append(selected, file)
		}
	}
	envFiles = append(selected, d.EnvironmentFile)
	gateway, port := "envoy", 8444
	if adapter == "shadi" {
		gateway, port = "agentbridge", 8443
	}
	config := DockerSetup{EnvoyTrustedIngressPeers: d.EnvoyTrustedIngressPeers, Version: 1, Bootstrap: "posix", Adapter: adapter, OwnerEnvironmentFile: d.EnvironmentFile, Installation: installation, StateDirectory: stateDirectory, Project: project, ProjectDirectory: d.ProjectDirectory, Files: files, EnvFiles: envFiles, IdentityFile: identity, OutputDirectory: filepath.Join(filepath.Dir(d.OutputDirectory), installation), GatewayService: gateway, GatewayHost: gateway, ListenerPort: port}
	if value := values["RUNTIME_IDENTITY_RECEIPT"]; value != "" {
		config.IdentityReceipt = resolveDeploymentPath(filepath.Dir(d.EnvironmentFile), value)
	}
	if value := values["RUNTIME_IDENTITY_PROJECTION"]; value != "" {
		if err := contract.StrictJSON([]byte(value), &config.IdentityProjection); err != nil || config.IdentityProjection == nil {
			return DockerSetup{}, environment.ErrInvalid
		}
	}
	if adapter == "openshell" {
		config.GatewayService, config.GatewayHost, config.ListenerPort = "openshell-middleware", "openshell-middleware", 15090
		config.OpenShell = &planmodel.OpenShellOptions{Gateway: values["OPENSHELL_GATEWAY"], Endpoint: values["OPENSHELL_GATEWAY_ENDPOINT"], GatewayID: values["OPENSHELL_GATEWAY_ID"], Audience: values["OPENSHELL_MIDDLEWARE_AUDIENCE"], Middleware: values["OPENSHELL_MIDDLEWARE_NAME"], ConfigDirectory: values["OPENSHELL_CLI_CONFIG_DIRECTORY"], PublicKeyFile: values["OPENSHELL_GATEWAY_PUBLIC_KEY_FILE"], TLSDirectory: values["OPENSHELL_MIDDLEWARE_TLS_DIRECTORY"]}
		if config.OpenShell.Audience == "" {
			config.OpenShell.Audience = "urn:ioc:openshell:mediation"
		}
		if config.OpenShell.Middleware == "" {
			config.OpenShell.Middleware = "ioc-mediation"
		}
	}
	if binary := values["SHADI_IDENTITY_BINARY"]; binary != "" {
		if !contract.DeploymentPath(binary) {
			return DockerSetup{}, environment.ErrInvalid
		}
		config.IdentityBinary = binary
	}
	if err := config.Validate(); err != nil {
		return DockerSetup{}, environment.ErrInvalid
	}
	return config, nil
}

func resolveDeploymentPath(directory, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(directory, path)
}

func deploymentPathList(directory, raw, separator string) ([]string, error) {
	parts := strings.Split(raw, separator)
	if len(parts) > 256 {
		return nil, environment.ErrInvalid
	}
	paths := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, environment.ErrInvalid
		}
		path := resolveDeploymentPath(directory, part)
		if !contract.DeploymentPath(path) {
			return nil, environment.ErrInvalid
		}
		paths = append(paths, path)
	}
	return paths, nil
}
