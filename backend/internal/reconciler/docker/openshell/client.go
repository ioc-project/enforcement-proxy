// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

func (d *Client) Recover(ctx context.Context, r *Receipt) error {
	// Inspect the exact recorded ID first. A successful inspect with foreign
	// ownership must never be treated as a missing container.
	raw, err := d.Executor.ExecutePlatform(ctx, "locate recorded OpenShell client", docker.ReadTimeout,
		"container", "ls", "--all", "--no-trunc", "--filter", "id="+r.ClientID, "--format", "{{.ID}}")
	if err != nil {
		return err
	}
	id := strings.TrimSpace(string(raw))
	if id != "" && id != r.ClientID {
		return errors.New("ambiguous recorded OpenShell client")
	}
	if id == "" {
		id, err = d.recreate(ctx, *r)
		if err != nil {
			return err
		}
	}
	client, err := d.clientState(ctx, id)
	if err != nil {
		return err
	}
	if !client.Running {
		if err := verifyRecoveryTrust(r.Gateway); err != nil {
			return err
		}
		if _, err := d.Executor.ExecutePlatform(ctx, "restart owned OpenShell client", 30*time.Second, "container", "start", id); err != nil {
			return err
		}
	}
	clientID, ip, err := d.Inspect(ctx, id)
	if err != nil {
		return err
	}
	if _, err := d.Executor.ExecutePlatform(ctx, "wait for recovered OpenShell client", 10*time.Second, "exec", clientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--client-healthcheck"); err != nil {
		return err
	}
	version, err := d.Executor.ExecutePlatform(ctx, "verify recovered OpenShell CLI", docker.ReadTimeout, "exec", clientID, "openshell", "--version")
	if err != nil || strings.TrimSpace(string(version)) != "openshell 0.1.6" {
		return errors.New("pinned OpenShell CLI v0.1.6 required for retirement")
	}
	// Preserve all sandbox identities and retirement state. A crash during later
	// deletion resumes through this client and the normal scoped inventory checks.
	r.ClientID, r.ClientIP = clientID, ip
	return artifactfs.AtomicJSON(d.ReceiptPath(), r, 0600)
}

func (d *Client) recreate(ctx context.Context, r Receipt) (string, error) {
	plan, err := d.ReadRecoveryPlan(r)
	if err != nil {
		return "", err
	}
	// Do not switch gateway trust while retiring an older generation.
	if err := verifyRecoveryTrust(r.Gateway); err != nil {
		return "", err
	}
	service := planmodel.OpenShellClientRecipe(plan.ClientImage, d.Scope.OutputDirectory, r.Gateway.ConfigDirectory, []json.RawMessage{})
	service["labels"] = map[string]string{OwnerLabel: d.Owner(), GenerationLabel: r.Generation}
	path := filepath.Join(d.Scope.OutputDirectory, "openshell", "recovery.compose.json")
	if err := artifactfs.AtomicJSON(path, map[string]any{"services": map[string]any{planmodel.OpenShellClient: service}}, 0600); err != nil {
		return "", err
	}
	args := []string{"compose", "--project-name", d.Scope.Project, "--project-directory", d.Scope.ProjectDirectory, "-f", path}
	// A previous attempt may have created the client but crashed before updating
	// the receipt. Adopt only the exact owned recovery generation, never a peer.
	lookup := func() (string, error) {
		raw, err := d.Executor.ExecutePlatform(ctx, "locate recovery OpenShell client", docker.ReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Scope.Project, "--filter", "label=com.docker.compose.service="+planmodel.OpenShellClient, "--format", "{{.ID}}")
		if err != nil {
			return "", err
		}
		id := strings.TrimSpace(string(raw))
		if id == "" {
			return "", nil
		}
		client, err := d.clientState(ctx, id)
		if err != nil || client.Owner != d.Owner() || client.Generation != r.Generation || client.Image != plan.ClientImage {
			return "", errors.New("OpenShell recovery client ownership/image mismatch")
		}
		return id, nil
	}
	id, err := lookup()
	if err != nil || id != "" {
		return id, err
	}
	if _, err := d.Executor.ExecutePlatform(ctx, "recreate owned OpenShell client", 30*time.Second, append(args, "up", "-d", "--no-deps", "--no-build", "--pull", "never", planmodel.OpenShellClient)...); err != nil {
		return "", err
	}
	id, err = lookup()
	if err == nil && id == "" {
		err = errors.New("OpenShell recovery client missing after creation")
	}
	return id, err
}

func verifyRecoveryTrust(gateway planmodel.OpenShellOptions) error {
	trust, err := Trust(gateway)
	if err != nil || gateway.TrustDigest == "" || trust.TrustDigest != gateway.TrustDigest {
		return errors.New("OpenShell client recovery trust differs from receipt")
	}
	return nil
}

// ReadRecoveryPlan validates the recorded immutable input before recovery can mutate native state.
func (d *Client) ReadRecoveryPlan(r Receipt) (planmodel.OpenShellPlan, error) {
	root, err := os.OpenRoot(d.Scope.OutputDirectory)
	if err != nil {
		return planmodel.OpenShellPlan{}, err
	}
	defer root.Close()
	file, err := root.Open(filepath.Join(materializer.OpenShellGenerations, r.Generation, "plan.json"))
	if err != nil {
		return planmodel.OpenShellPlan{}, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, materializer.MaxOpenShellPlanBytes+1))
	var plan planmodel.OpenShellPlan
	if err != nil || contract.StrictJSONLimit(raw, &plan, materializer.MaxOpenShellPlanBytes) != nil || !contract.ImageID(plan.ClientImage) || !reflect.DeepEqual(plan.Options, r.Gateway) {
		return planmodel.OpenShellPlan{}, errors.New("OpenShell client recovery requires the recorded immutable plan")
	}
	return plan, nil
}
