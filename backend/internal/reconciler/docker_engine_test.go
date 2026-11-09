// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type controlledDockerEngine struct {
	*fakeDockerPlatform
	id      string
	failure bool
}

func (p *controlledDockerEngine) EngineIdentity(context.Context) (string, error) {
	if p.failure {
		return "", errors.New("private-daemon-unavailable")
	}
	return p.id, nil
}
func persistedEngine(t *testing.T, c *DockerController) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.config.OutputDirectory, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err = json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	value, _ := state["engine_id"].(string)
	return value
}
func TestControllerDaemonIdentityFencesMutationAndRetirement(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(map[bool]string{false: "apply", true: "retirement"}[remove], func(t *testing.T) {
			c, platform, ids := controllerFixture(t)
			engine := &controlledDockerEngine{fakeDockerPlatform: platform, id: "daemon-a"}
			c.platform = engine
			platform.beforeApply = func() {
				if persistedEngine(t, c) != "daemon-a" {
					t.Fatal("first apply preceded durable daemon identity")
				}
			}
			if err := c.Reconcile(context.Background()); err != nil {
				t.Fatal(err)
			}
			if persistedEngine(t, c) != "daemon-a" {
				t.Fatal("daemon identity not bound")
			}
			engine.id = "daemon-b"
			if remove {
				ids.Workloads = nil
			} else {
				ids.Workloads[0].AgentID = "changed-id"
			}
			saveIdentity(t, c.config.IdentityFile, ids)
			if err := c.Reconcile(context.Background()); err == nil || !readControl(t, c).Revoked {
				t.Fatal("changed daemon retained admissions")
			}
			if platform.applies != 1 || len(platform.stopped) != 0 {
				t.Fatal("changed daemon received an apply or scoped stop")
			}
		})
	}
}
func TestControllerDaemonIdentitySurvivesRestartAndRejectsUnknownOldPhysicalState(t *testing.T) {
	c, platform, _ := controllerFixture(t)
	engine := &controlledDockerEngine{fakeDockerPlatform: platform, id: "daemon-a"}
	c.platform = engine
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	config := c.config
	c.Close()
	restarted, err := openDockerController(config, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err = restarted.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if persistedEngine(t, restarted) != "daemon-a" || readControl(t, restarted).Revoked {
		t.Fatal("same-engine restart did not requalify")
	}
	// Existing physical state without an engine proof is not a new installation.
	raw, err := os.ReadFile(filepath.Join(config.OutputDirectory, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	json.Unmarshal(raw, &saved)
	delete(saved, "engine_id")
	raw, _ = json.Marshal(saved)
	restarted.Close()
	os.WriteFile(filepath.Join(config.OutputDirectory, "state.json"), raw, 0600)
	unknown, err := openDockerController(config, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer unknown.Close()
	if err = unknown.Reconcile(context.Background()); err == nil || !readControl(t, unknown).Revoked {
		t.Fatal("unknown previous physical engine silently adopted")
	}
}
func TestUnavailableDaemonCannotAcquireNewBinding(t *testing.T) {
	c, platform, _ := controllerFixture(t)
	c.platform = &controlledDockerEngine{fakeDockerPlatform: platform, failure: true}
	err := c.Reconcile(context.Background())
	if err == nil || strings.Contains(err.Error(), "private-daemon") || !readControl(t, c).Revoked || platform.applies != 0 || persistedEngine(t, c) != "" {
		t.Fatal("unavailable daemon admitted, mutated, bound or leaked diagnostics")
	}
}
