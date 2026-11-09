// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"maps"
	"slices"
	"strings"
)

// Compose config escapes literal dollars for another Compose invocation. Decode
// only its values here, before image defaults are merged for native execution.
func openShellComposeValues(service ComposeService) ComposeService {
	decode := func(values []string) []string {
		values = slices.Clone(values)
		for i, value := range values {
			values[i] = strings.ReplaceAll(value, "$$", "$")
		}
		return values
	}
	service.Entrypoint = decode(service.Entrypoint)
	service.Command = decode(service.Command)
	if service.Healthcheck != nil {
		probe := *service.Healthcheck
		probe.Test = decode(probe.Test)
		service.Healthcheck = &probe
	}
	service.Environment = maps.Clone(service.Environment)
	for key, value := range service.Environment {
		service.Environment[key] = strings.ReplaceAll(value, "$$", "$")
	}
	return service
}
