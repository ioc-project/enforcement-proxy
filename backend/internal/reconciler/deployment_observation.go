// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
)

// A complete parent manifest remains authoritative even if an independently
// owned leaf environment is temporarily unreadable. Its stable context anchor
// preserves known inventory while stopping admissions only for that enrollment.
type dockerSetupObservation struct {
	Configs        []DockerSetup
	StateDirectory string
	Unavailable    map[string]string
}

func observeDockerDeployments(raw []byte) (dockerSetupObservation, error) {
	var manifest DockerDeploymentManifest
	if err := strictJSON(raw, &manifest); err != nil || manifest.Version != 1 || manifest.Deployments == nil || len(manifest.Deployments) > 256 || !deploymentPath(manifest.StateDirectory) {
		return dockerSetupObservation{}, errDeploymentContext
	}
	for i, deployment := range manifest.Deployments {
		if err := deployment.validate(manifest.StateDirectory); err != nil {
			return dockerSetupObservation{}, err
		}
		anchor := filepath.Dir(deployment.OutputDirectory)
		for _, prior := range manifest.Deployments[:i] {
			priorAnchor := filepath.Dir(prior.OutputDirectory)
			if deployment.Installation == prior.Installation || deployment.Project == prior.Project || runtimePathContains(anchor, priorAnchor) || runtimePathContains(priorAnchor, anchor) {
				return dockerSetupObservation{}, errDeploymentContext
			}
		}
	}
	observed := dockerSetupObservation{Configs: []DockerSetup{}, StateDirectory: manifest.StateDirectory, Unavailable: map[string]string{}}
	for _, deployment := range manifest.Deployments {
		config, err := deployment.compile(manifest.StateDirectory)
		if errors.Is(err, errInstallationEnvironment) {
			observed.Unavailable[filepath.Dir(deployment.OutputDirectory)] = deployment.Installation
			continue
		}
		if err != nil {
			return dockerSetupObservation{}, err
		}
		observed.Configs = append(observed.Configs, config)
	}
	if err := validateDockerInstallations(observed.Configs); err != nil {
		return dockerSetupObservation{}, err
	}
	return observed, nil
}

func observeDockerSetup(path string) (dockerSetupObservation, error) {
	raw, err := readDockerSetup(path)
	if err != nil {
		return dockerSetupObservation{}, err
	}
	var fields map[string]json.RawMessage
	if err := strictJSON(raw, &fields); err != nil {
		return dockerSetupObservation{}, errDeploymentContext
	}
	if _, enrolled := fields["deployments"]; enrolled {
		return observeDockerDeployments(raw)
	}
	configs, err := decodeDockerInstallations(raw)
	if err != nil {
		return dockerSetupObservation{}, err
	}
	var metadata struct {
		StateDirectory string `json:"state_directory"`
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return dockerSetupObservation{}, errDeploymentContext
	}
	state := metadata.StateDirectory
	if state == "" {
		if len(configs) == 0 {
			return dockerSetupObservation{}, errors.New("empty installation manifest requires state_directory for recovery")
		}
		state = filepath.Join(configs[0].OutputDirectory, "supervisor")
	}
	return dockerSetupObservation{Configs: configs, StateDirectory: state}, nil
}

func (s *installationSupervisor) updateObserved(ctx context.Context, observed dockerSetupObservation) error {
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
