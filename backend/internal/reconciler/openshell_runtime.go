// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const openShellOwnerLabel = "ioc.cisco.com/openshell-installation"
const openShellGenerationLabel = "ioc.cisco.com/generation"
const openShellServiceLabel = "ioc.cisco.com/service"

var openShellUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var openShellEnvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type openShellSandbox struct {
	WorkloadRef string `json:"workload_ref"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Service     string `json:"service"`
}
type openShellReceipt struct {
	Version          int                         `json:"version"`
	Generation       string                      `json:"generation"`
	ClientID         string                      `json:"client_id"`
	ClientIP         string                      `json:"client_ip"`
	Gateway          OpenShellOptions            `json:"gateway"`
	Sandboxes        map[string]openShellSandbox `json:"sandboxes"`
	Tunnels          map[string]OpenShellTunnel  `json:"tunnels"`
	Files            map[string]string           `json:"files"`
	SandboxesRetired bool                        `json:"sandboxes_retired,omitempty"`
}
type openShellStatus struct {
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

func openShellClientUser() string { return strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()) }

func (d *DockerRuntime) openShellOwner() string {
	return shortHash(d.Setup.Installation + "|" + d.Setup.Project + "|" + d.Setup.OutputDirectory)
}

func (d *DockerRuntime) openShellReceiptPath() string {
	return filepath.Join(d.Setup.OutputDirectory, "openshell", "receipt.json")
}

func (d *DockerRuntime) openShellCommand(ctx context.Context, r openShellReceipt, timeout time.Duration, extraEnvFile string, detach bool, args ...string) ([]byte, error) {
	if !dockerContainerID.MatchString(r.ClientID) {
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
	return d.executePlatform(ctx, "OpenShell CLI", timeout, command...)
}

func decodeOpenShell(raw []byte, value any) error {
	if len(raw) > maxDockerOutput || uniqueJSONKeys(raw) != nil || json.Unmarshal(raw, value) != nil {
		return errors.New("invalid structured OpenShell CLI response")
	}
	return nil
}

func (d *DockerRuntime) openShellGet(ctx context.Context, r openShellReceipt, name string) (openShellStatus, error) {
	raw, err := d.openShellCommand(ctx, r, dockerReadTimeout, "", false, "sandbox", "get", name, "--output", "json")
	var status openShellStatus
	if err == nil {
		err = decodeOpenShell(raw, &status)
	}
	return status, err
}

func (d *DockerRuntime) openShellInventory(ctx context.Context, r openShellReceipt) ([]openShellStatus, error) {
	var all []openShellStatus
	token := ""
	seen := map[string]bool{}
	for page := 0; page < 256; page++ {
		raw, err := d.openShellCommand(ctx, r, dockerReadTimeout, "", false, "sandbox", "list", "--output", "json", "--selector", openShellOwnerLabel+"="+d.openShellOwner(), "--page-size", "100", "--page-token", token)
		if err != nil {
			return nil, err
		}
		var response struct {
			Sandboxes []openShellStatus `json:"sandboxes"`
			Next      string            `json:"next_page_token"`
		}
		if err := decodeOpenShell(raw, &response); err != nil || response.Sandboxes == nil {
			return nil, errors.New("incomplete OpenShell sandbox inventory")
		}
		for _, status := range response.Sandboxes {
			if !openShellUUID.MatchString(status.ID) || !materialComponent(status.Name) || status.Workspace != "default" || status.Labels[openShellOwnerLabel] != d.openShellOwner() || seen[status.ID] {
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

func (d *DockerRuntime) readOpenShellReceipt() (openShellReceipt, error) {
	var r openShellReceipt
	raw, err := os.ReadFile(d.openShellReceiptPath())
	if err != nil {
		return r, err
	}
	if strictJSON(raw, &r) != nil || r.Version != 1 || !materialComponent(r.Generation) || !dockerContainerID.MatchString(r.ClientID) || r.Gateway.Validate() != nil || r.Sandboxes == nil {
		return r, errors.New("invalid durable OpenShell receipt; recovery required")
	}
	return r, nil
}

// The administrative client is exact Compose-owned state, never selected by a
// caller header or a CFN name. Its process and private tmpfs are reprovisioned on
// every physical generation. Retirement can recover it without starting agents.
type openShellClientState struct {
	ID, Project, Service, Directory, IP, Image, Owner, Generation string
	Running                                                       bool
}

func (d *DockerRuntime) openShellClientState(ctx context.Context, expected string) (openShellClientState, error) {
	if !dockerContainerID.MatchString(expected) {
		return openShellClientState{}, errors.New("invalid OpenShell client ID")
	}
	format := `{"id":{{json .Id}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"running":{{json .State.Running}},"ip":{{json (index .NetworkSettings.Networks "bridge").IPAddress}},"image":{{json .Image}},"owner":{{json (index .Config.Labels "ioc.cisco.com/openshell-installation")}},"generation":{{json (index .Config.Labels "ioc.cisco.com/generation")}}}`
	raw, err := d.executePlatform(ctx, "inspect OpenShell client", dockerReadTimeout, "container", "inspect", "--format", format, expected)
	var value openShellClientState
	if err != nil {
		return value, err
	}
	if decodeOpenShell(raw, &value) != nil || !dockerContainerID.MatchString(value.ID) || value.ID != expected || value.Project != d.Setup.Project || value.Service != openShellClient || value.Directory != d.Setup.ProjectDirectory {
		return value, errors.New("OpenShell client ownership mismatch")
	}
	return value, nil
}

func (d *DockerRuntime) inspectOpenShellClient(ctx context.Context, expected string) (string, string, error) {
	value, err := d.openShellClientState(ctx, expected)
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

// Only synthetic keys enter the administrative CLI environment. --env-from
// maps them back to the original sandbox keys without altering CLI trust/PATH.
func openShellApplicationEnvironment(directory string, values map[string]string) (string, []string, error) {
	aliases := map[string]string{}
	bindings := make([]string, 0, len(values))
	for i, key := range materialSortedNames(values) {
		if !openShellEnvKey.MatchString(key) {
			return "", nil, errors.New("unsupported OpenShell environment key")
		}
		alias := fmt.Sprintf("IOC_OPENSHELL_APP_ENV_%d", i)
		aliases[alias] = values[key]
		bindings = append(bindings, key+"="+alias)
	}
	path, err := openShellEnvironmentFile(directory, aliases)
	return path, bindings, err
}

func openShellEnvironmentFile(directory string, values map[string]string) (string, error) {
	f, err := os.CreateTemp(directory, ".environment-")
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		f.Close()
		if !success {
			os.Remove(f.Name())
		}
	}()
	for _, key := range materialSortedNames(values) {
		if !openShellEnvKey.MatchString(key) || strings.ContainsAny(values[key], "\x00\r\n") || len(values[key]) > 8192 {
			return "", errors.New("unsupported OpenShell environment")
		}
		if _, err := fmt.Fprintln(f, key+"="+values[key]); err != nil {
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	success = true
	return f.Name(), nil
}
