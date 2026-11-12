// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/environment"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

var (
	loadLiteralDotenv          = environment.Load
	parseLiteralDotenv         = environment.Parse
	errInstallationEnvironment = environment.ErrInvalid
)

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

// A complete parent manifest remains authoritative even if an independently
// owned leaf environment is temporarily unreadable. Its stable context anchor
// preserves known inventory while stopping admissions only for that enrollment.
type DockerSetupObservation struct {
	Configs        []DockerSetup
	StateDirectory string
	Unavailable    map[string]string
}

func observeDockerDeployments(raw []byte) (DockerSetupObservation, error) {
	var manifest DockerDeploymentManifest
	if err := contract.StrictJSON(raw, &manifest); err != nil || manifest.Version != 1 || manifest.Deployments == nil || len(manifest.Deployments) > 256 || !contract.DeploymentPath(manifest.StateDirectory) {
		return DockerSetupObservation{}, configuration.ErrDeploymentContext
	}
	for i, deployment := range manifest.Deployments {
		if err := deployment.Validate(manifest.StateDirectory); err != nil {
			return DockerSetupObservation{}, err
		}
		anchor := filepath.Dir(deployment.OutputDirectory)
		for _, prior := range manifest.Deployments[:i] {
			priorAnchor := filepath.Dir(prior.OutputDirectory)
			if deployment.Installation == prior.Installation || deployment.Project == prior.Project || contract.PathContains(anchor, priorAnchor) || contract.PathContains(priorAnchor, anchor) {
				return DockerSetupObservation{}, configuration.ErrDeploymentContext
			}
		}
	}
	observed := DockerSetupObservation{Configs: []DockerSetup{}, StateDirectory: manifest.StateDirectory, Unavailable: map[string]string{}}
	for _, deployment := range manifest.Deployments {
		config, err := deployment.Compile(manifest.StateDirectory)
		if errors.Is(err, errInstallationEnvironment) {
			observed.Unavailable[filepath.Dir(deployment.OutputDirectory)] = deployment.Installation
			continue
		}
		if err != nil {
			return DockerSetupObservation{}, err
		}
		observed.Configs = append(observed.Configs, config)
	}
	if err := validateDockerInstallations(observed.Configs); err != nil {
		return DockerSetupObservation{}, err
	}
	return observed, nil
}

func ObserveDockerSetup(path string) (DockerSetupObservation, error) {
	raw, err := readDockerSetup(path)
	if err != nil {
		return DockerSetupObservation{}, err
	}
	var fields map[string]json.RawMessage
	if err := contract.StrictJSON(raw, &fields); err != nil {
		return DockerSetupObservation{}, configuration.ErrDeploymentContext
	}
	if _, enrolled := fields["deployments"]; enrolled {
		return observeDockerDeployments(raw)
	}
	configs, err := decodeDockerInstallations(raw)
	if err != nil {
		return DockerSetupObservation{}, err
	}
	var metadata struct {
		StateDirectory string `json:"state_directory"`
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return DockerSetupObservation{}, configuration.ErrDeploymentContext
	}
	state := metadata.StateDirectory
	if state == "" {
		if len(configs) == 0 {
			return DockerSetupObservation{}, errors.New("empty installation manifest requires state_directory for recovery")
		}
		state = filepath.Join(configs[0].OutputDirectory, "supervisor")
	}
	return DockerSetupObservation{Configs: configs, StateDirectory: state}, nil
}

func (s *InstallationSupervisor) UpdateObserved(ctx context.Context, observed DockerSetupObservation) error {
	if err := s.updateAvailable(ctx, observed.Configs, observed.Unavailable); err != nil {
		return err
	}
	if s.report != nil {
		for anchor, id := range observed.Unavailable {
			for _, known := range s.known {
				if filepath.Dir(known.OutputDirectory) == anchor {
					id = known.Installation
					break
				}
			}
			s.report(id+"/Suspended", errInstallationEnvironment)
		}
	}
	return nil
}
