// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeploymentLeafFailureSuspendsOnlyItsWorkerAndPreservesRetirementInventory(t *testing.T) {
	path, firstEnv, manifest := deploymentContextFixture(t)
	root := filepath.Dir(firstEnv)
	first := manifest["deployments"].([]any)[0].(map[string]any)
	first["output_directory"] = filepath.Join(root, "state", "installations", "first-context", "compose-stable")
	second := map[string]any{}
	for key, value := range first {
		second[key] = value
	}
	second["project"] = "unrelated"
	second["installation"] = "second-installation"
	second["output_directory"] = filepath.Join(root, "state", "installations", "second-context", "second-installation")
	secondEnv := filepath.Join(root, "second.env")
	second["environment_file"] = secondEnv
	if err := os.WriteFile(secondEnv, []byte("RUNTIME_ADAPTER=envoy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest["deployments"] = []any{first, second}
	saveDeploymentManifest(t, path, manifest)
	if err := os.WriteFile(firstEnv, []byte("RUNTIME_ADAPTER=envoy\nRUNTIME_INSTALLATION_ID=first-owner-override\n"), 0600); err != nil {
		t.Fatal(err)
	}
	initial, err := observeDockerSetup(path)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 4)
	stopped := make(chan string, 4)
	retired := []string{}
	progressRequests := make(chan struct{})
	progress := make(chan string, 1)
	supervisor := installationSupervisor{journalPath: filepath.Join(root, "retirement-journal.json"), run: func(ctx context.Context, c DockerSetup, _ func(string, error)) error {
		started <- c.Installation
		if c.Installation == "second-installation" {
			for {
				select {
				case <-progressRequests:
					progress <- c.Installation
				case <-ctx.Done():
					stopped <- c.Installation
					return nil
				}
			}
		}
		<-ctx.Done()
		stopped <- c.Installation
		return nil
	}, retire: func(_ context.Context, c DockerSetup) error { retired = append(retired, c.Installation); return nil }}
	defer supervisor.suspend()
	ctx := context.Background()
	if err := supervisor.update(ctx, initial.Configs); err != nil {
		t.Fatal(err)
	}
	for range initial.Configs {
		<-started
	}
	validDone := supervisor.workers["second-installation"].done
	for _, failure := range []string{"invalid", "missing"} {
		if failure == "invalid" {
			if err := os.WriteFile(firstEnv, []byte("RUNTIME_ADAPTER='incomplete\n"), 0600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(firstEnv); err != nil {
			t.Fatal(err)
		}
		partial, err := observeDockerSetup(path)
		if err != nil {
			t.Fatalf("one unreadable leaf invalidated parent enrollment: %v", err)
		}
		if err := supervisor.updateObserved(ctx, partial); err != nil {
			t.Fatal(err)
		}
		if len(supervisor.workers) != 1 || supervisor.workers["second-installation"].done != validDone {
			t.Fatal("unrelated worker was stopped or restarted")
		}
		if _, known := supervisor.known["first-owner-override"]; !known || len(retired) != 0 {
			t.Fatal("unreadable leaf was inferred removed")
		}
		select {
		case progressRequests <- struct{}{}:
		case <-time.After(time.Second):
			t.Fatal("unrelated worker stopped making progress")
		}
		select {
		case id := <-progress:
			if id != "second-installation" {
				t.Fatal("wrong worker progressed")
			}
		case <-time.After(time.Second):
			t.Fatal("unrelated worker could not renew its work")
		}

	}
	select {
	case id := <-stopped:
		if id != "first-owner-override" {
			t.Fatal("unrelated worker stopped")
		}
	default:
		t.Fatal("broken leaf remained running")
	}
	restored := installationSupervisor{journalPath: supervisor.journalPath}
	if err := restored.restore(); err != nil {
		t.Fatal(err)
	}
	if len(restored.known) != 2 || len(restored.pendingRetirement) != 0 {
		t.Fatal("leaf failure changed durable retirement intent")
	}
	manifest["deployments"] = []any{second}
	saveDeploymentManifest(t, path, manifest)
	remaining, err := observeDockerSetup(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := supervisor.updateObserved(ctx, remaining); err != nil {
		t.Fatal(err)
	}
	if len(retired) != 1 || retired[0] != "first-owner-override" {
		t.Fatal("explicit enrollment removal did not retire retained binding")
	}
}

func TestDeploymentObservationRejectsStructurallyInvalidParent(t *testing.T) {
	path, _, manifest := deploymentContextFixture(t)
	manifest["unknown"] = true
	saveDeploymentManifest(t, path, manifest)
	if _, err := observeDockerSetup(path); err == nil {
		t.Fatal("invalid parent authority was treated as a leaf failure")
	}
}
