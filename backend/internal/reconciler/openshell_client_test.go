// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt-in: exercises the real packaged CLI container, not a live gateway or MAS.
func TestOpenShellClientRecoveryDocker(t *testing.T) {
	image := os.Getenv("IOC_TEST_OPENSHELL_CLIENT_IMAGE")
	if image == "" {
		t.Skip("set IOC_TEST_OPENSHELL_CLIENT_IMAGE to a cached operator image")
	}
	d, _ := openShellRetirementFixture(t)
	d.run = nil
	d.Setup.Project = "ioc-client-recovery-" + shortHash(d.Setup.OutputDirectory)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	docker := func(args ...string) []byte {
		t.Helper()
		raw, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("Docker fixture %v: %v\n%s", args, err, raw)
		}
		return raw
	}
	imageID := strings.TrimSpace(string(docker("image", "inspect", "--format", "{{.Id}}", image)))
	if !dockerImageID(imageID) {
		t.Fatal("not a pinned image ID")
	}
	r, err := d.readOpenShellReceipt()
	if err != nil {
		t.Fatal(err)
	}
	plan := OpenShellPlan{Options: r.Gateway, ClientImage: imageID}
	if err := atomicControlFile(filepath.Join(d.Setup.OutputDirectory, openShellGenerations, r.Generation, "plan.json"), plan, 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(d.Setup.OutputDirectory, "openshell", "recovery.compose.json")
	t.Cleanup(func() {
		if _, err := os.Stat(file); err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if raw, err := exec.CommandContext(ctx, "docker", "compose", "--project-name", d.Setup.Project, "--project-directory", d.Setup.ProjectDirectory, "-f", file, "down", "--timeout", "1").CombinedOutput(); err != nil {
			t.Errorf("fixture cleanup: %v\n%s", err, raw)
		}
	})
	if err := d.recoverOpenShellClient(ctx, &r); err != nil {
		t.Fatal("create recovery client", err)
	}
	first := r.ClientID
	// Simulate a crash after Compose creation but before receipt acknowledgement.
	r.ClientID = strings.Repeat("b", 64)
	if err := d.recoverOpenShellClient(ctx, &r); err != nil || r.ClientID != first {
		t.Fatal("adopt recovery client", err)
	}
	docker("container", "stop", "--time", "1", r.ClientID)
	if err := d.recoverOpenShellClient(ctx, &r); err != nil || r.ClientID != first {
		t.Fatal("restart recovery client", err)
	}
	docker("container", "rm", "--force", r.ClientID)
	if err := d.recoverOpenShellClient(ctx, &r); err != nil || r.ClientID == first {
		t.Fatal("recreate deleted client", err)
	}
	persisted, err := d.readOpenShellReceipt()
	if err != nil || persisted.ClientID != r.ClientID || persisted.SandboxesRetired || len(persisted.Sandboxes) != 1 {
		t.Fatal("recovery lost receipt authority", err)
	}
	var ports map[string]any
	if err := json.Unmarshal(docker("container", "inspect", "--format", "{{json .HostConfig.PortBindings}}", r.ClientID), &ports); err != nil || len(ports) != 0 {
		t.Fatal("recovery exposed ingress", err)
	}
}
