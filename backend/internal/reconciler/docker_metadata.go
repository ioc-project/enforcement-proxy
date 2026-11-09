// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

const imageStartupProjection = `{"id":{{json .Id}},"entrypoint":{{json (index .Config "Entrypoint")}},"command":{{json (index .Config "Cmd")}},"os":{{json .Os}},"architecture":{{json .Architecture}},"healthcheck":{{with (index .Config "Healthcheck")}}{{with (index . "Test")}}{{if ne (index . 0) "NONE"}}true{{else}}false{{end}}{{else}}false{{end}}{{else}}false{{end}}}`

// ResolveReplicaMetadata reads selected startup metadata and only a boolean
// readiness-probe presence. Image environments, probe commands, build history
// and arbitrary labels never leave the engine.
// An absent local image is an observation error, never a synthetic executable.
func (d *DockerRuntime) ResolveReplicaMetadata(ctx context.Context, ids IdentityConfig, model ComposeModel) (ComposeModel, error) {
	if err := ids.Validate(); err != nil {
		return model, err
	}
	selected := map[string]bool{d.Setup.GatewayService: true}
	applications := map[string]bool{}
	for _, identity := range ids.Workloads {
		platform, owner, err := parseWorkloadRef(identity.Reference)
		if err != nil || platform != "docker" || owner != d.Setup.Project {
			return model, errors.New("image startup selection is outside installation scope")
		}
		service := strings.SplitN(identity.Reference, "/service:", 2)[1]
		selected[service] = true
		applications[service] = true
		value, ok := model.Services[service]
		if !ok {
			return model, errors.New("declared application is absent")
		}
		for _, key := range []string{"SHADI_HOST_SERVICE", "SHADI_RECEIVER_SERVICE", "SHADI_MCP_HOST_SERVICE"} {
			if name := value.Environment[key]; name != "" {
				selected[name] = true
			}
		}
	}
	// Include only the declared dependency closure, including shared network
	// namespace owners. Its immutable artifacts are part of the same observation.
	visited := map[string]bool{}
	var dependencies func(string) error
	dependencies = func(name string) error {
		if visited[name] {
			return nil
		}
		visited[name] = true
		service, exists := model.Services[name]
		if !exists {
			return errors.New("declared deployment dependency is absent")
		}
		for dependency, policy := range service.DependsOn {
			if _, exists := model.Services[dependency]; !exists && policy.Required != nil && !*policy.Required {
				continue
			}
			selected[dependency] = true
			if err := dependencies(dependency); err != nil {
				return err
			}
		}
		if strings.HasPrefix(service.NetworkMode, "service:") {
			dependency := strings.TrimPrefix(service.NetworkMode, "service:")
			selected[dependency] = true
			if err := dependencies(dependency); err != nil {
				return err
			}
		}
		return nil
	}
	for _, name := range materialSortedNames(selected) {
		if err := dependencies(name); err != nil {
			return model, err
		}
	}
	images := map[string]bool{}
	for service := range selected {
		value, ok := model.Services[service]
		if !ok || value.Image == "" || strings.HasPrefix(value.Image, "-") {
			return model, errors.New("selected component requires an explicit existing image")
		}
		images[value.Image] = true
	}
	names := materialSortedNames(images)
	args := append([]string{"image", "inspect", "--format", imageStartupProjection}, names...)
	raw, err := d.execute(ctx, "read selected image startup metadata", dockerReadTimeout, args...)
	if err != nil {
		return model, err
	}
	type metadata struct {
		ID           string   `json:"id"`
		Entrypoint   []string `json:"entrypoint"`
		Command      []string `json:"command"`
		OS           string   `json:"os"`
		Architecture string   `json:"architecture"`
		Healthcheck  bool     `json:"healthcheck"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	resolved := map[string]metadata{}
	for _, name := range names {
		var item metadata
		if decoder.Decode(&item) != nil || !dockerImageID(item.ID) || item.OS != "linux" || (item.Architecture != "amd64" && item.Architecture != "arm64") {
			return model, errors.New("selected image startup metadata is invalid or unsupported")
		}
		resolved[name] = item
	}
	if decoder.Decode(new(any)) != io.EOF {
		return model, errors.New("unexpected image startup metadata")
	}
	services := make(map[string]ComposeService, len(model.Services))
	for name, value := range model.Services {
		services[name] = value
	}
	model.Services = services
	for service := range selected {
		value := model.Services[service]
		image := resolved[value.Image]
		if applications[service] {
			configured := image.Healthcheck
			if check := value.Healthcheck; check != nil {
				if check.Disable {
					configured = false
				} else if len(check.Test) > 0 {
					configured = (check.Test[0] == "CMD" || check.Test[0] == "CMD-SHELL") && len(check.Test) > 1
				}
			}
			if !configured {
				return model, errors.New("application " + service + " requires an enabled Docker healthcheck from its image or Compose readiness configuration")
			}
		}
		value.ImageID = image.ID
		value.ImagePlatform = image.OS + "/" + image.Architecture
		inheritCommand := value.Entrypoint == nil
		if value.Entrypoint == nil {
			value.Entrypoint = slices.Clone(image.Entrypoint)
		}
		if value.Command == nil {
			if inheritCommand {
				value.Command = slices.Clone(image.Command)
			} else {
				value.Command = []string{}
			}
		}
		model.Services[service] = value
	}
	return model, nil
}
func dockerImageID(value string) bool {
	return strings.HasPrefix(value, "sha256:") && dockerContainerID.MatchString(strings.TrimPrefix(value, "sha256:"))
}
