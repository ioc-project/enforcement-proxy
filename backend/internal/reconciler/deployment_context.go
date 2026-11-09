// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	Version             int      `json:"version"`
	Installation        string   `json:"installation"`
	Project             string   `json:"project"`
	ProjectDirectory    string   `json:"project_directory"`
	InvocationDirectory string   `json:"invocation_directory,omitempty"`
	Files               []string `json:"files"`
	EnvFiles            []string `json:"env_files"`
	EnvironmentFile     string   `json:"environment_file"`
	IdentityFile        string   `json:"identity_file"`
	OutputDirectory     string   `json:"output_directory"`
}

var errDeploymentContext = errors.New("invalid native Compose enrollment context")
var errInstallationEnvironment = errors.New("invalid or unavailable installation environment")

func deploymentPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && path != "/" && !strings.ContainsRune(path, 0)
}

func compileDockerDeployments(raw []byte) ([]DockerSetup, error) {
	observed, err := observeDockerDeployments(raw)
	if err != nil {
		return nil, err
	}
	if len(observed.Unavailable) > 0 {
		return nil, errInstallationEnvironment
	}
	return observed.Configs, nil
}

func (d DockerDeploymentContext) validate(stateDirectory string) error {
	if d.Version != 1 || !materialComponent(d.Installation) || filepath.Base(d.OutputDirectory) != d.Installation || len(d.Files) < 2 || !runtimeServiceName(d.Project) {
		return errDeploymentContext
	}
	paths := append([]string{d.ProjectDirectory, d.EnvironmentFile, d.IdentityFile, d.OutputDirectory}, d.Files...)
	paths = append(paths, d.EnvFiles...)
	if d.InvocationDirectory != "" {
		paths = append(paths, d.InvocationDirectory)
	}
	for _, path := range paths {
		if !deploymentPath(path) {
			return errDeploymentContext
		}
	}
	installationRoot := filepath.Join(filepath.Dir(stateDirectory), "installations")
	if d.OutputDirectory == installationRoot || !runtimePathContains(installationRoot, d.OutputDirectory) {
		return errDeploymentContext
	}
	return nil
}

func (d DockerDeploymentContext) compile(stateDirectory string) (DockerSetup, error) {
	if err := d.validate(stateDirectory); err != nil {
		return DockerSetup{}, err
	}
	values, err := loadLiteralDotenv(d.EnvironmentFile)
	if err != nil {
		return DockerSetup{}, errInstallationEnvironment
	}
	adapter := values["RUNTIME_ADAPTER"]
	if adapter != "envoy" && adapter != "shadi" && adapter != "openshell" {
		return DockerSetup{}, errInstallationEnvironment
	}
	installation := d.Installation
	if value := values["RUNTIME_INSTALLATION_ID"]; value != "" {
		installation = value
	}
	if !materialComponent(installation) {
		return DockerSetup{}, errInstallationEnvironment
	}
	identity := d.IdentityFile
	if value := values["RUNTIME_IDENTITY_FILE"]; value != "" {
		identity = resolveDeploymentPath(filepath.Dir(d.EnvironmentFile), value)
		if !deploymentPath(identity) {
			return DockerSetup{}, errInstallationEnvironment
		}
	}
	project := d.Project
	if value, present := values["COMPOSE_PROJECT_NAME"]; present {
		if !runtimeServiceName(value) {
			return DockerSetup{}, errInstallationEnvironment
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
			return DockerSetup{}, errInstallationEnvironment
		}
		files, err = deploymentPathList(invocation, value, separator)
		if err != nil {
			return DockerSetup{}, errInstallationEnvironment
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
		return DockerSetup{}, errInstallationEnvironment
	}
	files = append(selected, recipe)
	envFiles := append([]string{}, d.EnvFiles...)
	if value, present := values["COMPOSE_ENV_FILES"]; present {
		if value == "" {
			envFiles = nil
		} else {
			envFiles, err = deploymentPathList(invocation, value, ",")
			if err != nil {
				return DockerSetup{}, errInstallationEnvironment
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
	config := DockerSetup{Version: 1, Bootstrap: "posix", Adapter: adapter, OwnerEnvironmentFile: d.EnvironmentFile, Installation: installation, StateDirectory: stateDirectory, Project: project, ProjectDirectory: d.ProjectDirectory, Files: files, EnvFiles: envFiles, IdentityFile: identity, OutputDirectory: filepath.Join(filepath.Dir(d.OutputDirectory), installation), GatewayService: gateway, GatewayHost: gateway, ListenerPort: port}
	if value := values["RUNTIME_IDENTITY_RECEIPT"]; value != "" {
		config.IdentityReceipt = resolveDeploymentPath(filepath.Dir(d.EnvironmentFile), value)
	}
	if value := values["RUNTIME_IDENTITY_PROJECTION"]; value != "" {
		if err := strictJSON([]byte(value), &config.IdentityProjection); err != nil || config.IdentityProjection == nil {
			return DockerSetup{}, errInstallationEnvironment
		}
	}
	if adapter == "openshell" {
		config.GatewayService, config.GatewayHost, config.ListenerPort = "openshell-middleware", "openshell-middleware", 15090
		config.OpenShell = &OpenShellOptions{Gateway: values["OPENSHELL_GATEWAY"], Endpoint: values["OPENSHELL_GATEWAY_ENDPOINT"], GatewayID: values["OPENSHELL_GATEWAY_ID"], Audience: values["OPENSHELL_MIDDLEWARE_AUDIENCE"], Middleware: values["OPENSHELL_MIDDLEWARE_NAME"], ConfigDirectory: values["OPENSHELL_CLI_CONFIG_DIRECTORY"], PublicKeyFile: values["OPENSHELL_GATEWAY_PUBLIC_KEY_FILE"], TLSDirectory: values["OPENSHELL_MIDDLEWARE_TLS_DIRECTORY"]}
		if config.OpenShell.Audience == "" {
			config.OpenShell.Audience = "urn:ioc:openshell:mediation"
		}
		if config.OpenShell.Middleware == "" {
			config.OpenShell.Middleware = "ioc-mediation"
		}
	}
	if binary := values["SHADI_IDENTITY_BINARY"]; binary != "" {
		if !deploymentPath(binary) {
			return DockerSetup{}, errInstallationEnvironment
		}
		config.IdentityBinary = binary
	}
	if err := config.Validate(); err != nil {
		return DockerSetup{}, errInstallationEnvironment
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
		return nil, errInstallationEnvironment
	}
	paths := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, errInstallationEnvironment
		}
		path := resolveDeploymentPath(directory, part)
		if !deploymentPath(path) {
			return nil, errInstallationEnvironment
		}
		paths = append(paths, path)
	}
	return paths, nil
}
