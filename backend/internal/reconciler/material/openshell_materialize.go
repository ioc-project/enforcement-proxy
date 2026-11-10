// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package material

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

const OpenShellGenerations = "openshell-generations"

// Replicated routes expand beyond the setup-file limit. Publication and recovery
// must share a bound so an accepted generation remains recoverable.
const MaxOpenShellPlanBytes = 16 << 20

// OpenShell does not issue application credentials. Immutable controller input
// and applied UUID mappings stay on the same native volume as the common gate.
func MaterializeOpenShellPlan(plan planmodel.HTTPPlan, opts planmodel.EnvoyOptions) (MaterializedPlan, error) {
	if plan.OpenShell == nil || !contract.Component(plan.Generation) || !contract.DeploymentPath(opts.OutputDirectory) {
		return MaterializedPlan{}, artifactfs.ErrIntegrity
	}
	raw, err := json.MarshalIndent(plan.OpenShell, "", "  ")
	if err != nil {
		return MaterializedPlan{}, err
	}
	if len(raw) > MaxOpenShellPlanBytes {
		return MaterializedPlan{}, errors.New("OpenShell plan exceeds 16 MiB limit")
	}
	root, err := os.OpenRoot(opts.OutputDirectory)
	if err != nil {
		return MaterializedPlan{}, err
	}
	defer root.Close()
	if err := artifactfs.Directory(root, OpenShellGenerations, 0700); err != nil {
		return MaterializedPlan{}, err
	}
	name := filepath.Join(OpenShellGenerations, plan.Generation)
	// A staging sandbox has no network grants and no middleware dependency.
	deny := planmodel.OpenShellPolicy(nil, nil, plan.OpenShell.Options.Middleware)
	delete(deny, "network_middlewares")
	policy, _ := json.MarshalIndent(deny, "", "  ")
	files := map[string][]byte{"plan.json": raw, "compose.override.json": plan.ComposeOverride, "deny.json": policy}
	if _, err := root.Lstat(name); err == nil {
		for file, want := range files {
			got, err := root.ReadFile(filepath.Join(name, file))
			if err != nil || !bytes.Equal(got, want) {
				return MaterializedPlan{}, artifactfs.ErrIntegrity
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return MaterializedPlan{}, err
	} else {
		stage, err := artifactfs.TempDirectory(root, OpenShellGenerations, ".pending-")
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
			if err := artifactfs.Write(sub, file, raw, 0644); err != nil {
				return MaterializedPlan{}, err
			}
		}
		if err := artifactfs.SyncDirectory(sub, "."); err != nil {
			return MaterializedPlan{}, err
		}
		if err := root.Rename(stage, name); err != nil {
			return MaterializedPlan{}, err
		}
		if err := artifactfs.SyncDirectory(root, OpenShellGenerations); err != nil {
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
