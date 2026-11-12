// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package openshell owns the scoped native administrative CLI and durable receipts.
package openshell

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

type Scope struct {
	Installation, Project, ProjectDirectory, OutputDirectory string
}

// Executor preserves the separation between owner-aware Compose/image operations
// and the trusted native transport used for observation and recovery.
type Executor interface {
	Execute(context.Context, string, time.Duration, ...string) ([]byte, error)
	ExecutePlatform(context.Context, string, time.Duration, ...string) ([]byte, error)
}

type Client struct {
	Scope    Scope
	Executor Executor
}

const OwnerLabel = "ioc.cisco.com/openshell-installation"

const GenerationLabel = "ioc.cisco.com/generation"

const ServiceLabel = "ioc.cisco.com/service"

var UUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type Sandbox struct {
	WorkloadRef string `json:"workload_ref"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Service     string `json:"service"`
}

type Receipt struct {
	Version          int                                  `json:"version"`
	Generation       string                               `json:"generation"`
	ClientID         string                               `json:"client_id"`
	ClientIP         string                               `json:"client_ip"`
	Gateway          planmodel.OpenShellOptions           `json:"gateway"`
	Sandboxes        map[string]Sandbox                   `json:"sandboxes"`
	Tunnels          map[string]planmodel.OpenShellTunnel `json:"tunnels"`
	Files            map[string]string                    `json:"files"`
	SandboxesRetired bool                                 `json:"sandboxes_retired,omitempty"`
}

type Status struct {
	ID                    string            `json:"id"`
	Name                  string            `json:"name"`
	Workspace             string            `json:"workspace"`
	Phase                 string            `json:"phase"`
	Labels                map[string]string `json:"labels"`
	MainProcessInstanceID string            `json:"main_process_instance_id"`
	MainProcessStartedAt  int64             `json:"main_process_started_at_ms"`
	RestartCount          uint64            `json:"restart_count"`
	RestartPolicy         string            `json:"restart_policy"`
	PolicySource          string            `json:"policy_source"`
	Policy                json.RawMessage   `json:"policy"`
	Revision              uint64            `json:"revision"`
	Admission             struct {
		State         string `json:"state"`
		PolicyVersion uint64 `json:"policy_version"`
	} `json:"configuration_admission"`
}

func (d *Client) Owner() string {
	return contract.ShortHash(d.Scope.Installation + "|" + d.Scope.Project + "|" + d.Scope.OutputDirectory)
}

func (d *Client) ReceiptPath() string {
	return filepath.Join(d.Scope.OutputDirectory, "openshell", "receipt.json")
}

func (d *Client) Command(ctx context.Context, r Receipt, timeout time.Duration, extraEnvFile string, detach bool, args ...string) ([]byte, error) {
	if !contract.ContainerID.MatchString(r.ClientID) {
		return nil, errors.New("OpenShell client receipt missing")
	}
	command := []string{"exec"}
	if detach {
		command = append(command, "--detach")
	}
	if extraEnvFile != "" {
		command = append(command, "--env-file", extraEnvFile)
	}
	command = append(command, r.ClientID, "openshell", "--gateway", r.Gateway.Gateway, "--gateway-endpoint", r.Gateway.Endpoint, "--workspace", "default", "--color", "never")
	command = append(command, args...)
	return d.Executor.ExecutePlatform(ctx, "OpenShell CLI", timeout, command...)
}

func Decode(raw []byte, value any) error {
	if len(raw) > docker.MaxOutput || contract.UniqueJSONKeys(raw) != nil || json.Unmarshal(raw, value) != nil {
		return errors.New("invalid structured OpenShell CLI response")
	}
	return nil
}

func (d *Client) Get(ctx context.Context, r Receipt, name string) (Status, error) {
	raw, err := d.Command(ctx, r, docker.ReadTimeout, "", false, "sandbox", "get", name, "--output", "json")
	var status Status
	if err == nil {
		err = Decode(raw, &status)
	}
	return status, err
}

func (d *Client) Inventory(ctx context.Context, r Receipt) ([]Status, error) {
	var all []Status
	token := ""
	seen := map[string]bool{}
	for page := 0; page < 256; page++ {
		raw, err := d.Command(ctx, r, docker.ReadTimeout, "", false, "sandbox", "list", "--output", "json", "--selector", OwnerLabel+"="+d.Owner(), "--page-size", "100", "--page-token", token)
		if err != nil {
			return nil, err
		}
		var response struct {
			Sandboxes []Status `json:"sandboxes"`
			Next      string   `json:"next_page_token"`
		}
		if err := Decode(raw, &response); err != nil || response.Sandboxes == nil {
			return nil, errors.New("incomplete OpenShell sandbox inventory")
		}
		for _, status := range response.Sandboxes {
			if !UUID.MatchString(status.ID) || !contract.Component(status.Name) || status.Workspace != "default" || status.Labels[OwnerLabel] != d.Owner() || seen[status.ID] {
				return nil, errors.New("OpenShell inventory ownership mismatch")
			}
			seen[status.ID] = true
			all = append(all, status)
		}
		if response.Next == "" {
			return all, nil
		}
		if response.Next == token {
			return nil, errors.New("OpenShell inventory pagination did not advance")
		}
		token = response.Next
	}
	return nil, errors.New("OpenShell inventory exceeds limit")
}

func (d *Client) ReadReceipt() (Receipt, error) {
	var r Receipt
	raw, err := os.ReadFile(d.ReceiptPath())
	if err != nil {
		return r, err
	}
	if contract.StrictJSON(raw, &r) != nil || r.Version != 1 || !contract.Component(r.Generation) || !contract.ContainerID.MatchString(r.ClientID) || r.Gateway.Validate() != nil || r.Sandboxes == nil {
		return r, errors.New("invalid durable OpenShell receipt; recovery required")
	}
	return r, nil
}

// The administrative client is exact Compose-owned state, never selected by a
// caller header or a CFN name. Its process and private tmpfs are reprovisioned on
// every physical generation. Retirement can recover it without starting agents.
type clientState struct {
	ID, Project, Service, Directory, IP, Image, Owner, Generation string
	Running                                                       bool
}

func (d *Client) clientState(ctx context.Context, expected string) (clientState, error) {
	if !contract.ContainerID.MatchString(expected) {
		return clientState{}, errors.New("invalid OpenShell client ID")
	}
	format := `{"id":{{json .Id}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"running":{{json .State.Running}},"ip":{{json (index .NetworkSettings.Networks "bridge").IPAddress}},"image":{{json .Image}},"owner":{{json (index .Config.Labels "ioc.cisco.com/openshell-installation")}},"generation":{{json (index .Config.Labels "ioc.cisco.com/generation")}}}`
	raw, err := d.Executor.ExecutePlatform(ctx, "inspect OpenShell client", docker.ReadTimeout, "container", "inspect", "--format", format, expected)
	var value clientState
	if err != nil {
		return value, err
	}
	if Decode(raw, &value) != nil || !contract.ContainerID.MatchString(value.ID) || value.ID != expected || value.Project != d.Scope.Project || value.Service != planmodel.OpenShellClient || value.Directory != d.Scope.ProjectDirectory {
		return value, errors.New("OpenShell client ownership mismatch")
	}
	return value, nil
}

func (d *Client) Inspect(ctx context.Context, expected string) (string, string, error) {
	value, err := d.clientState(ctx, expected)
	if err != nil {
		return "", "", err
	}
	if !value.Running {
		return "", "", errors.New("OpenShell client is not running")
	}
	ip, err := netip.ParseAddr(value.IP)
	if err != nil || !ip.Is4() || ip.IsUnspecified() || ip.IsLoopback() {
		return "", "", errors.New("OpenShell client lacks an isolated Docker bridge endpoint")
	}
	return value.ID, value.IP, nil
}

func (d *Client) ImageEnvironment(ctx context.Context, image string) (map[string]string, error) {
	raw, err := d.Executor.Execute(ctx, "read OpenShell image environment", docker.ReadTimeout, "image", "inspect", "--format", `{{json .Config.Env}}`, image)
	if err != nil {
		return nil, err
	}
	var entries []string
	if json.Unmarshal(raw, &entries) != nil {
		return nil, errors.New("invalid OpenShell image environment metadata")
	}
	environment := make(map[string]string, len(entries))
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			return nil, errors.New("invalid OpenShell image environment entry")
		}
		// Match v0.1.6 canonical process defaults; explicit Compose values
		// are merged later. Reserved control variables must remain upstream-owned.
		if strings.HasPrefix(key, "OPENSHELL_") || key == "HOME" || key == "USER" || key == "SHELL" || key == "TERM" {
			continue
		}
		environment[key] = value
	}
	return environment, nil
}

func (d *Client) InstallPolicy(ctx context.Context, r Receipt, name, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The gateway's middleware channel may still be backing off after restart.
		// Reinstall only the same immutable policy; qualification remains separate.
		if _, err := d.Command(ctx, r, 10*time.Second, "", false, "policy", "set", name, "--policy", path); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
