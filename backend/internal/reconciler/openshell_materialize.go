// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const openShellGenerations = "openshell-generations"

// Replicated routes expand beyond the setup-file limit. Publication and recovery
// must share a bound so an accepted generation remains recoverable.
const maxOpenShellPlanBytes = 16 << 20

// OpenShell does not issue application credentials. Immutable controller input
// and applied UUID mappings stay on the same native volume as the common gate.
func MaterializeOpenShellPlan(plan HTTPPlan, opts EnvoyOptions) (MaterializedPlan, error) {
	if plan.OpenShell == nil || !materialComponent(plan.Generation) || !deploymentPath(opts.OutputDirectory) {
		return MaterializedPlan{}, errMaterialIntegrity
	}
	raw, err := json.MarshalIndent(plan.OpenShell, "", "  ")
	if err != nil {
		return MaterializedPlan{}, err
	}
	if len(raw) > maxOpenShellPlanBytes {
		return MaterializedPlan{}, errors.New("OpenShell plan exceeds 16 MiB limit")
	}
	root, err := os.OpenRoot(opts.OutputDirectory)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer root.Close()
	if err := materialDirectory(root, openShellGenerations, 0700); err != nil {
		return MaterializedPlan{}, err
	}
	name := filepath.Join(openShellGenerations, plan.Generation)
	// A staging sandbox has no network grants and no middleware dependency.
	deny := openShellPolicy(nil, nil, plan.OpenShell.Options.Middleware)
	delete(deny, "network_middlewares")
	policy, _ := json.MarshalIndent(deny, "", "  ")
	files := map[string][]byte{"plan.json": raw, "compose.override.json": plan.ComposeOverride, "deny.json": policy}
	if _, err := root.Lstat(name); err == nil {
		for file, want := range files {
			got, err := root.ReadFile(filepath.Join(name, file))
			if err != nil || !bytes.Equal(got, want) {
				return MaterializedPlan{}, errMaterialIntegrity
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return MaterializedPlan{}, err
	} else {
		stage, err := materialTempDirectory(root, openShellGenerations, ".pending-")
		if err != nil {
			return MaterializedPlan{}, err
		}
		defer root.RemoveAll(stage)
		sub, err := root.OpenRoot(stage)
		if err != nil {
			return MaterializedPlan{}, err
		}
		defer sub.Close()
		for file, raw := range files {
			if err := materialWrite(sub, file, raw, 0644); err != nil {
				return MaterializedPlan{}, err
			}
		}
		if err := materialSyncDirectory(sub, "."); err != nil {
			return MaterializedPlan{}, err
		}
		if err := root.Rename(stage, name); err != nil {
			return MaterializedPlan{}, err
		}
		if err := materialSyncDirectory(root, openShellGenerations); err != nil {
			return MaterializedPlan{}, err
		}
	}
	expiry := plan.OpenShell.Options.ExpiresAt
	if expiry.IsZero() {
		expiry = time.Now().Add(24 * time.Hour)
	}
	if !time.Now().Before(expiry) {
		return MaterializedPlan{}, errors.New("OpenShell installation credentials expired")
	}
	return MaterializedPlan{OverridePath: filepath.Join(opts.OutputDirectory, name, "compose.override.json"), ExpiresAt: expiry}, nil
}
