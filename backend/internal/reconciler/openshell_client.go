// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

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
)

// The same minimal administrative recipe is used for provisioning and recovery.
// Recovery omits ingress ports and never starts application services or tunnels.
func openShellClientRecipe(image, directory, config string, ports []json.RawMessage) map[string]any {
	return map[string]any{
		"image": image, "user": openShellClientUser(), "ports": ports,
		"entrypoint": []string{"python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--client"},
		"command":    []string{}, "network_mode": "bridge", "extra_hosts": []string{"host.docker.internal:host-gateway"},
		"read_only": true, "cap_drop": []string{"ALL"}, "security_opt": []string{"no-new-privileges:true"},
		"tmpfs":       []string{"/tmp:rw,noexec,nosuid,size=32m,mode=1777"},
		"environment": map[string]string{"XDG_CONFIG_HOME": "/tmp/openshell-cli", "HOME": "/tmp"},
		"volumes":     []VolumeMount{{"bind", directory, directory, true}, {"bind", config, "/run/openshell-cli", true}},
	}
}

func (d *DockerRuntime) recoverOpenShellClient(ctx context.Context, r *openShellReceipt) error {
	// Inspect the exact recorded ID first. A successful inspect with foreign
	// ownership must never be treated as a missing container.
	raw, err := d.executePlatform(ctx, "locate recorded OpenShell client", dockerReadTimeout,
		"container", "ls", "--all", "--no-trunc", "--filter", "id="+r.ClientID, "--format", "{{.ID}}")
	if err != nil {
		return err
	}
	id := strings.TrimSpace(string(raw))
	if id != "" && id != r.ClientID {
		return errors.New("ambiguous recorded OpenShell client")
	}
	if id == "" {
		id, err = d.recreateOpenShellClient(ctx, *r)
		if err != nil {
			return err
		}
	}
	client, err := d.openShellClientState(ctx, id)
	if err != nil {
		return err
	}
	if !client.Running {
		if err := verifyOpenShellRecoveryTrust(r.Gateway); err != nil {
			return err
		}
		if _, err := d.executePlatform(ctx, "restart owned OpenShell client", 30*time.Second, "container", "start", id); err != nil {
			return err
		}
	}
	clientID, ip, err := d.inspectOpenShellClient(ctx, id)
	if err != nil {
		return err
	}
	if _, err := d.executePlatform(ctx, "wait for recovered OpenShell client", 10*time.Second, "exec", clientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--client-healthcheck"); err != nil {
		return err
	}
	version, err := d.executePlatform(ctx, "verify recovered OpenShell CLI", dockerReadTimeout, "exec", clientID, "openshell", "--version")
	if err != nil || strings.TrimSpace(string(version)) != "openshell 0.1.6" {
		return errors.New("pinned OpenShell CLI v0.1.6 required for retirement")
	}
	// Preserve all sandbox identities and retirement state. A crash during later
	// deletion resumes through this client and the normal scoped inventory checks.
	r.ClientID, r.ClientIP = clientID, ip
	return atomicControlFile(d.openShellReceiptPath(), r, 0600)
}

func (d *DockerRuntime) recreateOpenShellClient(ctx context.Context, r openShellReceipt) (string, error) {
	root, err := os.OpenRoot(d.Setup.OutputDirectory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := root.Open(filepath.Join(openShellGenerations, r.Generation, "plan.json"))
	if err != nil {
		return "", err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxOpenShellPlanBytes+1))
	var plan OpenShellPlan
	if err != nil || strictJSONLimit(raw, &plan, maxOpenShellPlanBytes) != nil || !dockerImageID(plan.ClientImage) || !reflect.DeepEqual(plan.Options, r.Gateway) {
		return "", errors.New("OpenShell client recovery requires the recorded immutable plan")
	}
	// Do not switch gateway trust while retiring an older generation.
	if err := verifyOpenShellRecoveryTrust(r.Gateway); err != nil {
		return "", err
	}
	service := openShellClientRecipe(plan.ClientImage, d.Setup.OutputDirectory, r.Gateway.ConfigDirectory, []json.RawMessage{})
	service["labels"] = map[string]string{openShellOwnerLabel: d.openShellOwner(), openShellGenerationLabel: r.Generation}
	path := filepath.Join(d.Setup.OutputDirectory, "openshell", "recovery.compose.json")
	if err := atomicControlFile(path, map[string]any{"services": map[string]any{openShellClient: service}}, 0600); err != nil {
		return "", err
	}
	args := []string{"compose", "--project-name", d.Setup.Project, "--project-directory", d.Setup.ProjectDirectory, "-f", path}
	// A previous attempt may have created the client but crashed before updating
	// the receipt. Adopt only the exact owned recovery generation, never a peer.
	lookup := func() (string, error) {
		raw, err := d.executePlatform(ctx, "locate recovery OpenShell client", dockerReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--filter", "label=com.docker.compose.service="+openShellClient, "--format", "{{.ID}}")
		if err != nil {
			return "", err
		}
		id := strings.TrimSpace(string(raw))
		if id == "" {
			return "", nil
		}
		client, err := d.openShellClientState(ctx, id)
		if err != nil || client.Owner != d.openShellOwner() || client.Generation != r.Generation || client.Image != plan.ClientImage {
			return "", errors.New("OpenShell recovery client ownership/image mismatch")
		}
		return id, nil
	}
	id, err := lookup()
	if err != nil || id != "" {
		return id, err
	}
	if _, err := d.executePlatform(ctx, "recreate owned OpenShell client", 30*time.Second, append(args, "up", "-d", "--no-deps", "--no-build", "--pull", "never", openShellClient)...); err != nil {
		return "", err
	}
	id, err = lookup()
	if err == nil && id == "" {
		err = errors.New("OpenShell recovery client missing after creation")
	}
	return id, err
}

func verifyOpenShellRecoveryTrust(gateway OpenShellOptions) error {
	trust, err := openShellTrust(gateway)
	if err != nil || gateway.TrustDigest == "" || trust.TrustDigest != gateway.TrustDigest {
		return errors.New("OpenShell client recovery trust differs from receipt")
	}
	return nil
}
