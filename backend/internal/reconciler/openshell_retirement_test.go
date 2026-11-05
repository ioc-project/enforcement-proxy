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
)

type openShellRetirementFixtureState struct {
	failure  string
	running  map[string]bool
	native   map[string]openShellStatus
	stops    []string
	cliCalls int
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
	client, gateway, foreign := strings.Repeat("b", 64), strings.Repeat("f", 64), strings.Repeat("9", 64)
	owned := openShellStatus{ID: "11111111-2222-4333-8444-555555555555", Name: "owned-sandbox", Workspace: "default", Labels: map[string]string{openShellOwnerLabel: d.openShellOwner()}}
	unrelated := openShellStatus{ID: "99999999-2222-4333-8444-555555555555", Name: "unrelated-sandbox", Workspace: "default", Labels: map[string]string{openShellOwnerLabel: "unrelated-installation"}}
	state := &openShellRetirementFixtureState{running: map[string]bool{client: true, gateway: true, foreign: true}, native: map[string]openShellStatus{owned.Name: owned, unrelated.Name: unrelated}}
	r := openShellReceipt{Version: 1, Generation: "generation", ClientID: client, ClientIP: "172.17.0.20", Gateway: policy, Sandboxes: map[string]openShellSandbox{"worker-0": {ID: owned.ID, Name: owned.Name, Service: "worker"}}}
	if err := os.MkdirAll(filepath.Dir(d.openShellReceiptPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
		t.Fatal(err)
	}
	d.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
		a := command.Args
		encode := func(value any) ([]byte, error) { return json.Marshal(value) }
		if a[0] == "info" {
			return encode("test-daemon")
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "inspect" {
			if a[len(a)-1] != client {
				t.Fatal("inspected unrelated client")
			}
			return encode(map[string]any{"id": client, "project": d.Setup.Project, "service": openShellClient, "directory": d.Setup.ProjectDirectory, "running": state.running[client], "ip": "172.17.0.20"})
		}
		if len(a) > 1 && a[0] == "container" && a[1] == "ls" {
			var raw []byte
			for _, item := range []struct{ id, service string }{{client, openShellClient}, {gateway, d.Setup.GatewayService}, {foreign, "unrelated-service"}} {
				line, _ := encode(map[string]string{"id": item.id, "service": item.service, "working_dir": d.Setup.ProjectDirectory, "oneoff": "false"})
				raw = append(raw, line...)
				raw = append(raw, '\n')
			}
			return raw, nil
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
			if !state.running[client] {
				t.Fatal("used stopped client after durable native retirement")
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
	for _, failure := range []string{"inventory", "ownership", "delete", "pending", "stop", "stopped-client"} {
		t.Run(failure, func(t *testing.T) {
			d, state := openShellRetirementFixture(t)
			state.failure = failure
			if failure == "stopped-client" {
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
