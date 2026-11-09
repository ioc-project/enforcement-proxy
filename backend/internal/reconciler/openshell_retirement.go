// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (d *DockerRuntime) RetireOpenShell(ctx context.Context) error {
	r, err := d.readOpenShellReceipt()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.SandboxesRetired {
		return nil
	}
	if err := d.recoverOpenShellClient(ctx, &r); err != nil {
		return err
	}
	items, err := d.openShellInventory(ctx, r)
	if err != nil {
		return err
	}
	for _, status := range items {
		// Recheck immutable UUID immediately before deleting by its verified name.
		current, err := d.openShellGet(ctx, r, status.Name)
		if err != nil || current.ID != status.ID || current.Labels[openShellOwnerLabel] != d.openShellOwner() {
			return errors.New("OpenShell retirement identity changed")
		}
		if _, err := d.openShellCommand(ctx, r, 30*time.Second, "", false, "sandbox", "delete", status.Name); err != nil {
			return err
		}
	}
	remaining, err := d.openShellInventory(ctx, r)
	if err != nil {
		return err
	}
	if len(remaining) > 0 {
		return errors.New("OpenShell sandbox retirement still pending")
	}
	// Persist native retirement before stopping its administrative client. A
	// retry after a partial container stop no longer needs that client running.
	r.SandboxesRetired = true
	return atomicControlFile(d.openShellReceiptPath(), r, 0600)
}

func (d *DockerRuntime) clearRetiredOpenShellReceipt() error {
	r, err := d.readOpenShellReceipt()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && !r.SandboxesRetired {
		return errors.New("OpenShell retirement has no confirmed empty native inventory")
	}
	root, err := os.OpenRoot(filepath.Dir(d.openShellReceiptPath()))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(filepath.Base(d.openShellReceiptPath())); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return materialSyncDirectory(root, ".")
}

func (d *DockerRuntime) removeOpenShellOriginals(ctx context.Context, services []string) error {
	if err := d.stopCompose(ctx, services); err != nil {
		return err
	}
	for _, service := range services {
		raw, err := d.executePlatform(ctx, "list original OpenShell application", dockerReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--filter", "label=com.docker.compose.service="+service, "--format", "{{.ID}}")
		if err != nil {
			return err
		}
		for _, id := range strings.Fields(string(raw)) {
			if !dockerContainerID.MatchString(id) {
				return errors.New("invalid original application container")
			}
			metadata, err := d.executePlatform(ctx, "recheck original OpenShell ownership", dockerReadTimeout, "container", "inspect", "--format", `{"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"running":{{json .State.Running}}}`, id)
			if err != nil {
				return err
			}
			var owner struct {
				Project, Service, Directory, Oneoff string
				Running                             bool
			}
			if decodeOpenShell(metadata, &owner) != nil || owner.Project != d.Setup.Project || owner.Service != service || owner.Directory != d.Setup.ProjectDirectory || !strings.EqualFold(owner.Oneoff, "false") || owner.Running {
				return errors.New("original application ownership changed before removal")
			}
			// stopCompose checked provenance for every selected original. Do not
			// remove volumes or application data when retiring the unconfined copy.
			if _, err := d.executePlatform(ctx, "remove original OpenShell application", 10*time.Second, "container", "rm", id); err != nil {
				return err
			}
		}
	}
	return nil
}
