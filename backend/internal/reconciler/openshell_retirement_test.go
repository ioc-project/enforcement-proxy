// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type openShellRetirementFixtureState struct {
	failure         string
	running         map[string]bool
	native          map[string]openShellStatus
	stops           []string
	cliCalls        int
	client          string
	generation      string
	starts, creates int
}

func openShellRetirementFixture(t *testing.T) (*DockerRuntime, *openShellRetirementFixtureState) {
	t.Helper()
	ids, model, opts, policy := openShellFixture(t)
	ids.Workloads = []WorkloadIdentity{}
	identity := filepath.Join(t.TempDir(), "identities.json")
	saveIdentity(t, identity, ids)
	d := &DockerRuntime{Setup: DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, IdentityFile: identity, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}}
	c, err := openDockerController(d.Setup, d)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	// Real disposable trust material makes recovery verify the recorded digest.
	if err := os.MkdirAll(filepath.Join(opts.OutputDirectory, "generations"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(opts.OutputDirectory)
	if err != nil {
		t.Fatal(err)
	}
	ca, key, caPEM, err := materialCA(root, opts.Installation, false)
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	cert, private, _, err := materialLeaf(ca, key, time.Now(), "localhost", "")
	if err != nil {
		t.Fatal(err)
	}
	policy.ConfigDirectory, policy.TLSDirectory = filepath.Join(t.TempDir(), "cli"), t.TempDir()
	policy.PublicKeyFile = filepath.Join(policy.TLSDirectory, "public.pem")
	for _, dir := range []string{policy.TLSDirectory, filepath.Join(policy.ConfigDirectory, "openshell", "gateways", policy.Gateway, "mtls")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{"tls.crt": cert, "tls.key": private, "ca.crt": caPEM, "public.pem": []byte("test public key")} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	policy, err = openShellTrust(policy)
	if err != nil {
		t.Fatal(err)
	}
	d.Setup.OpenShell = &policy
	client, gateway, foreign := strings.Repeat("b", 64), strings.Repeat("f", 64), strings.Repeat("9", 64)
	owned := openShellStatus{ID: "11111111-2222-4333-8444-555555555555", Name: "owned-sandbox", Workspace: "default", Labels: map[string]string{openShellOwnerLabel: d.openShellOwner()}}
	unrelated := openShellStatus{ID: "99999999-2222-4333-8444-555555555555", Name: "unrelated-sandbox", Workspace: "default", Labels: map[string]string{openShellOwnerLabel: "unrelated-installation"}}
	state := &openShellRetirementFixtureState{client: client, running: map[string]bool{client: true, gateway: true, foreign: true}, native: map[string]openShellStatus{owned.Name: owned, unrelated.Name: unrelated}}
	r := openShellReceipt{Version: 1, Generation: "generation", ClientID: client, ClientIP: "172.17.0.20", Gateway: policy, Sandboxes: map[string]openShellSandbox{"worker-0": {ID: owned.ID, Name: owned.Name, Service: "worker"}}}
	state.generation = r.Generation
	if err := os.MkdirAll(filepath.Dir(d.openShellReceiptPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
		t.Fatal(err)
	}
	plans := filepath.Join(opts.OutputDirectory, openShellGenerations, r.Generation)
	if err := os.MkdirAll(plans, 0700); err != nil {
		t.Fatal(err)
	}
	if err := atomicControlFile(filepath.Join(plans, "plan.json"), OpenShellPlan{Options: policy, ClientImage: model.Services[openShellClient].ImageID}, 0600); err != nil {
		t.Fatal(err)
	}
	d.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
		a := command.Args
		encode := func(value any) ([]byte, error) { return json.Marshal(value) }
		if a[0] == "info" {
			return encode("test-daemon")
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "inspect" {
			if a[len(a)-1] != state.client {
				t.Fatal("inspected unrelated client")
			}
			project := d.Setup.Project
			if state.failure == "client-ownership" {
				project = "foreign"
			}
			return encode(map[string]any{"id": state.client, "project": project, "service": openShellClient, "directory": d.Setup.ProjectDirectory, "running": state.running[state.client], "ip": "172.17.0.20", "image": model.Services[openShellClient].ImageID, "owner": d.openShellOwner(), "generation": state.generation})
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "ls" {
			if slices.Contains(a, "{{.ID}}") {
				if state.failure == "client-list" {
					return nil, errors.New("Docker unavailable")
				}
				for _, arg := range a {
					if strings.HasPrefix(arg, "id=") && arg != "id="+state.client {
						return nil, nil
					}
				}
				return []byte(state.client), nil
			}
			var raw []byte
			for _, item := range []struct{ id, service string }{{state.client, openShellClient}, {gateway, d.Setup.GatewayService}, {foreign, "unrelated-service"}} {
				line, _ := encode(map[string]string{"id": item.id, "service": item.service, "working_dir": d.Setup.ProjectDirectory, "oneoff": "false"})
				raw = append(raw, line...)
				raw = append(raw, '\n')
			}
			return raw, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "start" {
			if a[2] != state.client {
				t.Fatal("started unowned client")
			}
			state.starts++
			if state.failure == "client-start" {
				return nil, errors.New("start failed")
			}
			state.running[state.client] = true
			return nil, nil
		}
		if a[0] == "compose" && slices.Contains(a, "up") {
			if state.client != "" || a[len(a)-1] != openShellClient || len(d.Setup.Files) != 1 {
				t.Fatal("unexpected recovery recreation")
			}
			raw, err := os.ReadFile(a[slices.Index(a, "-f")+1])
			var recipe ComposeModel
			if err != nil || json.Unmarshal(raw, &recipe) != nil {
				t.Fatal("invalid recovery recipe", err)
			}
			service := recipe.Services[openShellClient]
			if len(recipe.Services) != 1 || service.Image != model.Services[openShellClient].ImageID || len(service.Ports) != 0 || len(service.Volumes) != 2 || !service.Volumes[1].ReadOnly || service.Volumes[1].Source != policy.ConfigDirectory {
				t.Fatal("recovery widened scope or changed pinned trust/image")
			}
			state.client = strings.Repeat("e", 64)
			state.running[state.client] = true
			state.creates++
			if state.failure == "client-create" {
				return nil, errors.New("lost create acknowledgement")
			}
			return nil, nil
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "stop" {
			for _, id := range a[4:] {
				if id == foreign {
					t.Fatal("stopped unrelated container")
				}
				state.stops = append(state.stops, id)
				state.running[id] = false
				if state.failure == "stop" {
					return nil, errors.New("partial stop")
				}
			}
			return nil, nil
		}
		if a[0] == "exec" {
			state.cliCalls++
			if !state.running[state.client] {
				t.Fatal("used stopped client after durable native retirement")
			}
			if slices.Contains(a, "--client-healthcheck") {
				if state.failure == "client-health" {
					return nil, errors.New("trust initialization failed")
				}
				return nil, nil
			}
			if slices.Contains(a, "--version") {
				return []byte("openshell 0.1.6"), nil
			}
			if i := slices.Index(a, "list"); i >= 0 {
				if state.failure == "inventory" {
					return nil, errors.New("inventory unavailable")
				}
				if a[slices.Index(a, "--selector")+1] != openShellOwnerLabel+"="+d.openShellOwner() {
					t.Fatal("unscoped sandbox inventory")
				}
				items := []openShellStatus{}
				for _, item := range state.native {
					if item.Labels[openShellOwnerLabel] == d.openShellOwner() || state.failure == "ownership" {
						items = append(items, item)
					}
				}
				return encode(map[string]any{"sandboxes": items, "next_page_token": ""})
			}
			if i := slices.Index(a, "get"); i >= 0 {
				return encode(state.native[a[i+1]])
			}
			if i := slices.Index(a, "delete"); i >= 0 {
				name := a[i+1]
				if name != owned.Name {
					t.Fatal("deleted unrelated sandbox")
				}
				if state.failure == "delete" {
					return nil, errors.New("delete unavailable")
				}
				if state.failure != "pending" {
					delete(state.native, name)
				}
				return nil, nil
			}
		}
		return nil, errors.New("unexpected retirement command")
	}
	return d, state
}

func TestOpenShellZeroIdentityRetirementIsRepeatableAndPreservesUnrelatedResources(t *testing.T) {
	d, state := openShellRetirementFixture(t)
	sentinel := filepath.Join(filepath.Dir(d.openShellReceiptPath()), "unrelated.keep")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := openDockerController(d.Setup, d)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for range 2 {
		if err := c.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
		if c.state.Phase != "Retired" || !readControl(t, c).Revoked {
			t.Fatal("zero identity did not remain retired")
		}
		if _, err := os.Stat(d.openShellReceiptPath()); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("completed receipt retained", err)
		}
	}
	if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err != nil {
		t.Fatal("repeated down failed", err)
	}
	if state.running[strings.Repeat("b", 64)] || !state.running[strings.Repeat("9", 64)] || len(state.native) != 1 || state.native["unrelated-sandbox"].ID == "" {
		t.Fatal("retirement left owned resources or removed unrelated ones")
	}
	if raw, err := os.ReadFile(sentinel); err != nil || string(raw) != "keep" {
		t.Fatal("cleared unrelated state")
	}
}

func TestOpenShellRetirementFailuresRetainReceiptAndAuthority(t *testing.T) {
	for _, failure := range []string{"inventory", "ownership", "delete", "pending", "stop", "client-start", "client-list", "client-ownership", "client-health"} {
		t.Run(failure, func(t *testing.T) {
			d, state := openShellRetirementFixture(t)
			state.failure = failure
			if failure == "client-start" || failure == "client-ownership" {
				state.running[strings.Repeat("b", 64)] = false
			}
			if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err == nil {
				t.Fatal("partial retirement accepted")
			}
			r, err := d.readOpenShellReceipt()
			if err != nil {
				t.Fatal("lost partial retirement receipt", err)
			}
			if r.SandboxesRetired != (failure == "stop") {
				t.Fatal("unconfirmed native retirement persisted")
			}
			if failure != "stop" && len(state.stops) != 0 {
				t.Fatal("stopped administrative client before native retirement")
			}
			if state.native["unrelated-sandbox"].ID == "" || !state.running[strings.Repeat("9", 64)] {
				t.Fatal("failure touched unrelated resources")
			}
		})
	}
}

func TestOpenShellRetirementRetryAfterPartialClientStopUsesDurableEmptyInventory(t *testing.T) {
	d, state := openShellRetirementFixture(t)
	state.failure = "stop"
	if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err == nil {
		t.Fatal("partial stop accepted")
	}
	r, err := d.readOpenShellReceipt()
	if err != nil || !r.SandboxesRetired || state.running[r.ClientID] {
		t.Fatal("native retirement was not persisted before client stopped", err)
	}
	calls := state.cliCalls
	state.failure = ""
	if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err != nil {
		t.Fatal("retry required stopped client", err)
	}
	if state.cliCalls != calls {
		t.Fatal("retry used stopped administrative client")
	}
	if _, err := os.Stat(d.openShellReceiptPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("completed receipt retained", err)
	}
}

func TestOpenShellCannotClearUnretiredReceipt(t *testing.T) {
	d, _ := openShellRetirementFixture(t)
	if err := d.clearRetiredOpenShellReceipt(); err == nil {
		t.Fatal("cleared active receipt without native retirement")
	}
	if _, err := d.readOpenShellReceipt(); err != nil {
		t.Fatal("lost active receipt", err)
	}
}

func TestOpenShellRetirementRecoversLostClientsForReconcileAndDown(t *testing.T) {
	for _, lost := range []string{"stopped", "removed"} {
		for _, operation := range []string{"reconcile", "down"} {
			t.Run(lost+"/"+operation, func(t *testing.T) {
				d, state := openShellRetirementFixture(t)
				state.running[state.client] = false
				if lost == "removed" {
					state.client = ""
				}
				if operation == "reconcile" {
					c, err := openDockerController(d.Setup, d)
					if err != nil {
						t.Fatal(err)
					}
					defer c.Close()
					if err := c.Reconcile(context.Background()); err != nil {
						t.Fatal(err)
					}
					if c.state.Phase != "Retired" || !readControl(t, c).Revoked {
						t.Fatal("recovery reactivated binding")
					}
				} else if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err != nil {
					t.Fatal(err)
				}
				if state.starts+state.creates != 1 || state.running[state.client] || len(state.native) != 1 || state.native["unrelated-sandbox"].ID == "" || !state.running[strings.Repeat("9", 64)] {
					t.Fatal("recovery missed owned resources or touched unrelated resources")
				}
				if _, err := os.Stat(d.openShellReceiptPath()); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("retired receipt not cleared", err)
				}
			})
		}
	}
}

func TestOpenShellRecoveryResumesAfterLostCreateAcknowledgement(t *testing.T) {
	d, state := openShellRetirementFixture(t)
	original, _ := d.readOpenShellReceipt()
	state.client, state.failure = "", "client-create"
	if err := d.RetireOpenShell(context.Background()); err == nil {
		t.Fatal("lost acknowledgement accepted")
	}
	retained, err := d.readOpenShellReceipt()
	if err != nil || retained.ClientID != original.ClientID || retained.SandboxesRetired || len(state.native) != 2 {
		t.Fatal("failed recovery lost authority", err)
	}
	// New client exists, but the old receipt still points to its predecessor.
	state.failure = "delete"
	if err := d.RetireOpenShell(context.Background()); err == nil {
		t.Fatal("failed delete accepted")
	}
	retained, err = d.readOpenShellReceipt()
	if err != nil || retained.ClientID != state.client || retained.SandboxesRetired || retained.Sandboxes["worker-0"] != original.Sandboxes["worker-0"] || state.creates != 1 {
		t.Fatal("recovery identity not persisted before retirement", err)
	}
	state.failure = ""
	if err := d.Stop(context.Background(), []string{d.Setup.GatewayService}); err != nil {
		t.Fatal(err)
	}
	if state.creates != 1 || len(state.native) != 1 {
		t.Fatal("retry recreated client or lost inventory")
	}
}

func TestOpenShellRecoveryRejectsUnverifiedReplacementAndMissingAuthority(t *testing.T) {
	for _, failure := range []string{"missing-plan", "changed-plan", "changed-trust", "foreign-client", "multiple-clients"} {
		t.Run(failure, func(t *testing.T) {
			d, state := openShellRetirementFixture(t)
			r, _ := d.readOpenShellReceipt()
			state.client = ""
			path := filepath.Join(d.Setup.OutputDirectory, openShellGenerations, r.Generation, "plan.json")
			switch failure {
			case "missing-plan":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "changed-plan":
				if err := atomicControlFile(path, OpenShellPlan{ClientImage: "unpinned:latest"}, 0600); err != nil {
					t.Fatal(err)
				}
			case "changed-trust":
				if err := os.WriteFile(r.Gateway.PublicKeyFile, []byte("rotated"), 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign-client", "multiple-clients":
				state.client = strings.Repeat("e", 64)
				state.failure = "client-ownership"
				if failure == "multiple-clients" {
					previous := d.run
					d.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
						if slices.Contains(cmd.Args, "{{.ID}}") && slices.Contains(cmd.Args, "label=com.docker.compose.service="+openShellClient) {
							return []byte(state.client + "\n" + strings.Repeat("f", 64)), nil
						}
						return previous(ctx, cmd)
					}
				}
			}
			if err := d.RetireOpenShell(context.Background()); err == nil {
				t.Fatal("unsafe recovery accepted")
			}
			if state.starts != 0 || state.creates != 0 || state.cliCalls != 0 || len(state.native) != 2 {
				t.Fatal("unverified recovery executed a side effect")
			}
			retained, err := d.readOpenShellReceipt()
			if err != nil || retained.ClientID != r.ClientID || retained.SandboxesRetired {
				t.Fatal("unsafe recovery lost receipt", err)
			}
		})
	}
}
