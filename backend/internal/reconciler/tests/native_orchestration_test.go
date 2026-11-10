// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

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

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/pki"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

type openShellRetirementFixtureState struct {
	failure         string
	running         map[string]bool
	native          map[string]native.Status
	stops           []string
	cliCalls        int
	client          string
	generation      string
	starts, creates int
}

func openShellRetirementFixture(t *testing.T) (*reconciler.DockerRuntime, *openShellRetirementFixtureState) {
	t.Helper()
	ids, model, opts, policy := openShellFixture(t)
	ids.Workloads = []reconciler.WorkloadIdentity{}
	identity := filepath.Join(t.TempDir(), "identities.json")
	saveIdentity(t, identity, ids)
	d := &reconciler.DockerRuntime{Setup: reconciler.DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, IdentityFile: identity, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}}
	c, err := openController(d.Setup, d)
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
	ca, key, caPEM, err := pki.CA(root, opts.Installation, false)
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	cert, private, _, err := pki.Leaf(ca, key, time.Now(), "localhost", "")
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
	policy, err = native.Trust(policy)
	if err != nil {
		t.Fatal(err)
	}
	d.Setup.OpenShell = &policy
	client, gateway, foreign := strings.Repeat("b", 64), strings.Repeat("f", 64), strings.Repeat("9", 64)
	owned := native.Status{ID: "11111111-2222-4333-8444-555555555555", Name: "owned-sandbox", Workspace: "default", Labels: map[string]string{native.OwnerLabel: nativeClientForTest(d).Owner()}}
	unrelated := native.Status{ID: "99999999-2222-4333-8444-555555555555", Name: "unrelated-sandbox", Workspace: "default", Labels: map[string]string{native.OwnerLabel: "unrelated-installation"}}
	state := &openShellRetirementFixtureState{client: client, running: map[string]bool{client: true, gateway: true, foreign: true}, native: map[string]native.Status{owned.Name: owned, unrelated.Name: unrelated}}
	r := native.Receipt{Version: 1, Generation: "generation", ClientID: client, ClientIP: "172.17.0.20", Gateway: policy, Sandboxes: map[string]native.Sandbox{"worker-0": {ID: owned.ID, Name: owned.Name, Service: "worker"}}}
	state.generation = r.Generation
	if err := os.MkdirAll(filepath.Dir(nativeClientForTest(d).ReceiptPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := artifactfs.AtomicJSON(nativeClientForTest(d).ReceiptPath(), r, 0600); err != nil {
		t.Fatal(err)
	}
	plans := filepath.Join(opts.OutputDirectory, materializer.OpenShellGenerations, r.Generation)
	if err := os.MkdirAll(plans, 0700); err != nil {
		t.Fatal(err)
	}
	if err := artifactfs.AtomicJSON(filepath.Join(plans, "plan.json"), reconciler.OpenShellPlan{Options: policy, ClientImage: model.Services[planmodel.OpenShellClient].ImageID}, 0600); err != nil {
		t.Fatal(err)
	}
	d.Executor = func(_ context.Context, command docker.Command) ([]byte, error) {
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
			return encode(map[string]any{"id": state.client, "project": project, "service": planmodel.OpenShellClient, "directory": d.Setup.ProjectDirectory, "running": state.running[state.client], "ip": "172.17.0.20", "image": model.Services[planmodel.OpenShellClient].ImageID, "owner": nativeClientForTest(d).Owner(), "generation": state.generation})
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
			for _, item := range []struct{ id, service string }{{state.client, planmodel.OpenShellClient}, {gateway, d.Setup.GatewayService}, {foreign, "unrelated-service"}} {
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
			if state.client != "" || a[len(a)-1] != planmodel.OpenShellClient || len(d.Setup.Files) != 1 {
				t.Fatal("unexpected recovery recreation")
			}
			raw, err := os.ReadFile(a[slices.Index(a, "-f")+1])
			var recipe reconciler.ComposeModel
			if err != nil || json.Unmarshal(raw, &recipe) != nil {
				t.Fatal("invalid recovery recipe", err)
			}
			service := recipe.Services[planmodel.OpenShellClient]
			if len(recipe.Services) != 1 || service.Image != model.Services[planmodel.OpenShellClient].ImageID || len(service.Ports) != 0 || len(service.Volumes) != 2 || !service.Volumes[1].ReadOnly || service.Volumes[1].Source != policy.ConfigDirectory {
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
				if a[slices.Index(a, "--selector")+1] != native.OwnerLabel+"="+nativeClientForTest(d).Owner() {
					t.Fatal("unscoped sandbox inventory")
				}
				items := []native.Status{}
				for _, item := range state.native {
					if item.Labels[native.OwnerLabel] == nativeClientForTest(d).Owner() || state.failure == "ownership" {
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

func TestOpenShellImmutableMaterialAndSharedControllerLifecycle(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	path := filepath.Join(t.TempDir(), "identities.json")
	saveIdentity(t, path, ids)
	setup := reconciler.DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/deployment/compose.yaml"}, IdentityFile: path, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}
	fake := &fakeDockerPlatform{model: model, digest: "model", physical: "sandbox-instance-one"}
	c, err := openController(setup, fake)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fake.beforeApply = func() {
		if !readControl(t, c).Revoked {
			t.Fatal("applied before common lease revocation")
		}
	}
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := readControl(t, c)
	fake.physical = "sandbox-restarted"
	if c.Reconcile(context.Background()) == nil || !readControl(t, c).Revoked {
		t.Fatal("restarted sandbox renewed old generation")
	}
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if first.Generation == readControl(t, c).Generation {
		t.Fatal("restart reused activation generation")
	}
	if fake.applies != 2 {
		t.Fatal("replacement not applied")
	}
	n := 2
	service := fake.model.Services["worker"]
	service.Scale = &n
	fake.model.Services["worker"] = service
	fake.digest = "scaled"
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fake.applies != 3 {
		t.Fatal("scaling did not reconcile")
	}
	prior := readControl(t, c)
	c.Close()
	reopened, err := openController(setup, fake)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	c = reopened
	if !readControl(t, c).Revoked {
		t.Fatal("writer restart did not revoke")
	}
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if readControl(t, c).Generation == prior.Generation || fake.applies != 4 {
		t.Fatal("writer restart reused prior generation")
	}
	ids.Workloads = []reconciler.WorkloadIdentity{}
	saveIdentity(t, path, ids)
	if err := c.Reconcile(context.Background()); err != nil || c.state.Phase != "Retired" || !readControl(t, c).Revoked {
		t.Fatal("removal did not retire common lease", err)
	}
	plan, err := reconciler.BuildOpenShellPlan(func() reconciler.IdentityConfig { i, _, _, _ := openShellFixture(t); return i }(), model, opts, policy)
	if err != nil {
		t.Fatal(err)
	}
	material, err := reconciler.MaterializeOpenShellPlan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(material.OverridePath, []byte(`{"services":{}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.MaterializeOpenShellPlan(plan, opts); err == nil {
		t.Fatal("mutated generation accepted")
	}
}

func TestOpenShellShortExternalCertificateDoesNotChurnAndStillBoundsLease(t *testing.T) {
	ids, model, opts, policy := openShellFixture(t)
	policy.ExpiresAt = time.Now().Add(10 * time.Second).UTC()
	path := filepath.Join(t.TempDir(), "identities.json")
	saveIdentity(t, path, ids)
	setup := reconciler.DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "openshell", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, IdentityFile: path, OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort, OpenShell: &policy}
	fake := &fakeDockerPlatform{model: model, digest: "unchanged", physical: "same-sandboxes"}
	c, err := openController(setup, fake)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	first := readControl(t, c)
	for range 3 {
		if err := c.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	current := readControl(t, c)
	if fake.applies != 1 || current.Generation != first.Generation || current.Revoked {
		t.Fatal("short external certificate caused replacement churn")
	}
	if current.ExpiresAt.After(policy.ExpiresAt) {
		t.Fatal("lease outlived external certificate")
	}
	policy.ExpiresAt = time.Now().Add(-time.Second).UTC()
	if err := c.Reconcile(ctx); err == nil || !readControl(t, c).Revoked {
		t.Fatal("expired external certificate remained active")
	}
	if fake.applies != 1 {
		t.Fatal("expired certificate reached apply")
	}
}

func TestOpenShellOrphansCannotBeAdoptedOrSilentlyRetired(t *testing.T) {
	for _, artifact := range []string{materializer.OpenShellGenerations, "openshell"} {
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
			if adopted, err := openController(config, platform); err == nil {
				adopted.Close()
				t.Fatal("lost state must prevent adoption of remaining native artifacts")
			}
			if err := reconciler.RetireDockerInstallation(context.Background(), config); err == nil {
				t.Fatal("lost state must require recovery, not silent retirement")
			}
		})
	}
}

func TestOpenShellZeroIdentityRetirementIsRepeatableAndPreservesUnrelatedResources(t *testing.T) {
	d, state := openShellRetirementFixture(t)
	sentinel := filepath.Join(filepath.Dir(nativeClientForTest(d).ReceiptPath()), "unrelated.keep")
	if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := openController(d.Setup, d)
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
		if _, err := os.Stat(nativeClientForTest(d).ReceiptPath()); !errors.Is(err, os.ErrNotExist) {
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
					c, err := openController(d.Setup, d)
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
				if _, err := os.Stat(nativeClientForTest(d).ReceiptPath()); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("retired receipt not cleared", err)
				}
			})
		}
	}
}

func nativeClientForTest(d *reconciler.DockerRuntime) *native.Client {
	return &native.Client{Scope: native.Scope{Installation: d.Setup.Installation, Project: d.Setup.Project, ProjectDirectory: d.Setup.ProjectDirectory, OutputDirectory: d.Setup.OutputDirectory}}
}
