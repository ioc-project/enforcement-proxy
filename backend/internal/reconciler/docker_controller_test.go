// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type fakeDockerPlatform struct {
	model        ComposeModel
	digest       string
	physical     string
	applies      int
	fail         bool
	beforeApply  func()
	beforeVerify func()
	stopped      []string
	lastPlan     HTTPPlan
}

func (f *fakeDockerPlatform) EngineIdentity(context.Context) (string, error) {
	return "test-daemon", nil
}

func (f *fakeDockerPlatform) Model(context.Context) (ComposeModel, string, error) {
	return f.model, f.digest, nil
}
func (f *fakeDockerPlatform) Apply(_ context.Context, plan HTTPPlan, _ string, _ []string) error {
	f.lastPlan = plan
	f.applies++
	if f.beforeApply != nil {
		f.beforeApply()
	}
	if f.fail {
		return errors.New("apply failed")
	}
	return nil
}
func (f *fakeDockerPlatform) Verify(context.Context, HTTPPlan) (string, error) {
	if f.beforeVerify != nil {
		f.beforeVerify()
	}
	if f.fail {
		return "", errors.New("incomplete observation")
	}
	return f.physical, nil
}
func (f *fakeDockerPlatform) Stop(_ context.Context, services []string) error {
	f.stopped = append(f.stopped, services...)
	return nil
}
func controllerFixture(t *testing.T) (*DockerController, *fakeDockerPlatform, IdentityConfig) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	cfg := DockerSetup{Bootstrap: "posix", Version: 1, Adapter: "envoy", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/deployment/compose.yaml"}, IdentityFile: filepath.Join(t.TempDir(), "identities.json"), OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort}
	saveIdentity(t, cfg.IdentityFile, ids)
	f := &fakeDockerPlatform{model: model, digest: "model-v1", physical: "container-generation-one"}
	c, err := openDockerController(cfg, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, f, ids
}
func saveIdentity(t *testing.T, path string, ids IdentityConfig) {
	t.Helper()
	b, _ := json.Marshal(ids)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}
func readControl(t *testing.T, c *DockerController) runtimegate.State {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.config.OutputDirectory, "control", "control.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s runtimegate.State
	if err = json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDockerControllerFencesReplacementAndRenewsOnlyVerifiedSetup(t *testing.T) {
	c, f, ids := controllerFixture(t)
	ctx := context.Background()
	f.beforeApply = func() {
		if !readControl(t, c).Revoked {
			t.Fatal("apply before revocation")
		}
	}
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	first := readControl(t, c)
	if first.Revoked || f.applies != 1 {
		t.Fatal("first generation not active")
	}
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if f.applies != 1 || readControl(t, c).Revision <= first.Revision {
		t.Fatal("no-op recreated containers or failed to renew")
	}
	ids.Workloads[0].AgentID = "replacement-caller"
	saveIdentity(t, c.config.IdentityFile, ids)
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	second := readControl(t, c)
	if second.Generation == first.Generation || second.Epoch == first.Epoch {
		t.Fatal("replacement reused old fence")
	}
	oldGate, err := runtimegate.NewFile(filepath.Join(c.config.OutputDirectory, "control", "control.json"), first.Epoch, first.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if oldGate.Check() == nil {
		t.Fatal("retired runtime admitted requests")
	}
	f.fail = true
	if c.Reconcile(ctx) == nil || !readControl(t, c).Revoked {
		t.Fatal("incomplete observation renewed lease")
	}
}
func TestDockerControllerInvalidInputPartialApplyAndRestart(t *testing.T) {
	c, f, ids := controllerFixture(t)
	ctx := context.Background()
	f.fail = true
	if c.Reconcile(ctx) == nil || !readControl(t, c).Revoked {
		t.Fatal("failed apply activated")
	}
	f.fail = false
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	before := readControl(t, c)
	if err := os.WriteFile(c.config.IdentityFile, []byte("invalid:"), 0600); err != nil {
		t.Fatal(err)
	}
	if c.Reconcile(ctx) == nil || !readControl(t, c).Revoked {
		t.Fatal("invalid input kept active")
	}
	saveIdentity(t, c.config.IdentityFile, ids)
	cfg := c.config
	c.Close()
	next, err := openDockerController(cfg, f)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err := next.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if readControl(t, next).Revision <= before.Revision {
		t.Fatal("restart rolled back revisions")
	}
	if !readControl(t, next).ExpiresAt.Before(time.Now().Add(31 * time.Second)) {
		t.Fatal("unbounded lease")
	}
}
func TestDockerControllerEmptyDeclarationRetiresAndRejectsSecondWriter(t *testing.T) {
	c, f, ids := controllerFixture(t)
	ctx := context.Background()
	if _, err := openDockerController(c.config, f); err == nil {
		t.Fatal("two writers acquired installation")
	}
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	ids.Workloads = []WorkloadIdentity{}
	saveIdentity(t, c.config.IdentityFile, ids)
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if !readControl(t, c).Revoked || len(f.stopped) < 4 {
		t.Fatal("removal did not revoke and stop owned workloads")
	}
}
func TestDockerControllerPhysicalRecreationRequiresReapply(t *testing.T) {
	c, f, _ := controllerFixture(t)
	ctx := context.Background()
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	before := readControl(t, c)
	f.physical = "replacement-container"
	if err := c.Reconcile(ctx); err == nil {
		t.Fatal("unqualified replacement renewed lease")
	}
	if !readControl(t, c).Revoked {
		t.Fatal("drift not fenced")
	}
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if f.applies != 2 || readControl(t, c).Generation == before.Generation {
		t.Fatal("replacement not freshly qualified")
	}
}

func TestDockerControllerDoesNotActivateInputReplacedDuringApply(t *testing.T) {
	for _, change := range []string{"identity", "model"} {
		t.Run(change, func(t *testing.T) {
			c, f, ids := controllerFixture(t)
			f.beforeApply = func() {
				if change == "identity" {
					ids.Workloads = []WorkloadIdentity{}
					saveIdentity(t, c.config.IdentityFile, ids)
				} else {
					f.digest = "new-deployment"
				}
			}
			if c.Reconcile(context.Background()) == nil || !readControl(t, c).Revoked {
				t.Fatal("superseded desired state became Active")
			}
		})
	}
}

func TestDockerControllerLeaseIsBoundedByPhysicalObservation(t *testing.T) {
	c, f, _ := controllerFixture(t)
	var observedAt time.Time
	f.beforeVerify = func() { observedAt = time.Now() }
	for _, phase := range []string{"initial", "renewal"} {
		if err := c.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
		if control := readControl(t, c); control.ExpiresAt.After(observedAt.Add(runtimegate.DefaultMaxLease)) {
			t.Fatalf("%s activation extends validity beyond its physical observation", phase)
		}
	}
}
