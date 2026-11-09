// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenShellArtifactsDoNotLookLikeLostEnvoyPKI(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	if err := os.MkdirAll(opts.OutputDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	native, err := BuildOpenShellPlan(ids, model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	first, err := MaterializeOpenShellPlan(native, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(opts.OutputDirectory, "pki")); !os.IsNotExist(err) {
		t.Fatal("NVIDIA must not create unused application PKI")
	}
	httpIDs, httpModel, httpOpts := httpFixture(t)
	httpOpts.OutputDirectory, httpOpts.Installation, httpOpts.Epoch = opts.OutputDirectory, opts.Installation, opts.Epoch
	http, err := BuildHTTPPlan(httpIDs, httpModel, httpOpts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MaterializeHTTPPlan(http, httpOpts); err != nil {
		t.Fatalf("switching from OpenShell to Envoy failed: %v", err)
	}
	if next, err := MaterializeOpenShellPlan(native, opts); err != nil || next.OverridePath != first.OverridePath {
		t.Fatalf("returning to the same immutable NVIDIA generation failed: %v", err)
	}
	if _, err := MaterializeHTTPPlan(http, httpOpts); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(opts.OutputDirectory, "pki", "ca.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := MaterializeHTTPPlan(http, httpOpts); err == nil {
		t.Fatal("lost Envoy PKI must still fail closed, never be regenerated")
	}
}

func TestOpenShellOrphansCannotBeAdoptedOrSilentlyRetired(t *testing.T) {
	for _, artifact := range []string{openShellGenerations, "openshell"} {
		t.Run(artifact, func(t *testing.T) {
			c, platform, _ := controllerFixture(t)
			config := c.config
			c.Close()
			if err := os.Remove(filepath.Join(config.OutputDirectory, "state.json")); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Join(config.OutputDirectory, "control")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(config.OutputDirectory, artifact), 0700); err != nil {
				t.Fatal(err)
			}
			if adopted, err := openDockerController(config, platform); err == nil {
				adopted.Close()
				t.Fatal("lost state must prevent adoption of remaining native artifacts")
			}
			if err := retireDockerInstallation(context.Background(), config); err == nil {
				t.Fatal("lost state must require recovery, not silent retirement")
			}
		})
	}
}
