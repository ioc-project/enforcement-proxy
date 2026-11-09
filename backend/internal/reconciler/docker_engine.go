// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// EngineIdentity reads only a nonsecret daemon identifier through the trusted
// process transport. Owner configuration cannot redirect this control client.
func (d *DockerRuntime) EngineIdentity(ctx context.Context) (string, error) {
	raw, err := d.executePlatform(ctx, "read daemon identity", dockerReadTimeout, "info", "--format", "{{json .ID}}")
	if err != nil {
		return "", errors.New("Docker daemon identity unavailable")
	}
	var identity string
	if json.Unmarshal(raw, &identity) != nil || !validDaemonIdentity(identity) {
		return "", errors.New("Docker daemon identity invalid")
	}
	return identity, nil
}
func validDaemonIdentity(identity string) bool {
	return identity != "" && len(identity) <= 1024 && identity == strings.TrimSpace(identity) && !strings.ContainsAny(identity, "\x00\r\n")
}
func (c *DockerController) qualifyEngine(ctx context.Context) error {
	identity, err := c.platform.EngineIdentity(ctx)
	if err != nil || !validDaemonIdentity(identity) {
		return errors.New("Docker daemon identity unavailable or invalid")
	}
	if c.state.EngineID == "" {
		if c.state.Generation != "" || c.state.Physical != "" || len(c.state.Services) > 0 {
			return errors.New("previous physical state has no Docker daemon identity; explicit recovery required")
		}
		c.state.EngineID = identity
		return c.persist()
	}
	if c.state.EngineID != identity {
		return errors.New("Docker daemon identity changed; installation recovery required")
	}
	return nil
}
