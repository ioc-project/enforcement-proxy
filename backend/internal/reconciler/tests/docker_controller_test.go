// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type fakeDockerPlatform struct {
	model        reconciler.ComposeModel
	digest       string
	physical     string
	applies      int
	fail         bool
	beforeApply  func()
	beforeVerify func()
	stopped      []string
	lastPlan     reconciler.HTTPPlan
}

func (f *fakeDockerPlatform) EngineIdentity(context.Context) (string, error) {
	return "test-daemon", nil
}

func (f *fakeDockerPlatform) Model(context.Context) (reconciler.ComposeModel, string, error) {
	return f.model, f.digest, nil
}

func (f *fakeDockerPlatform) Apply(_ context.Context, plan reconciler.HTTPPlan, _ string, _ []string) error {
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

func (f *fakeDockerPlatform) Verify(context.Context, reconciler.HTTPPlan) (string, error) {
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

func controllerFixture(t *testing.T) (*controllerHandle, *fakeDockerPlatform, reconciler.IdentityConfig) {
	t.Helper()
	ids, model, opts := httpFixture(t)
	cfg := reconciler.DockerSetup{Bootstrap: "posix", Version: 1, Adapter: "envoy", Installation: opts.Installation, Project: model.Name, ProjectDirectory: t.TempDir(), Files: []string{"/deployment/compose.yaml"}, IdentityFile: filepath.Join(t.TempDir(), "identities.json"), OutputDirectory: opts.OutputDirectory, GatewayService: opts.GatewayService, GatewayHost: opts.GatewayHost, ListenerPort: opts.ListenerPort}
	saveIdentity(t, cfg.IdentityFile, ids)
	f := &fakeDockerPlatform{model: model, digest: "model-v1", physical: "container-generation-one"}
	c, err := openController(cfg, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, f, ids
}

func saveIdentity(t *testing.T, path string, ids reconciler.IdentityConfig) {
	t.Helper()
	b, _ := json.Marshal(ids)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func readControl(t *testing.T, c *controllerHandle) runtimegate.State {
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
	next, err := openController(cfg, f)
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
	if _, err := openController(c.config, f); err == nil {
		t.Fatal("two writers acquired installation")
	}
	if err := c.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	ids.Workloads = []reconciler.WorkloadIdentity{}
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
					ids.Workloads = []reconciler.WorkloadIdentity{}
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

type controlledDockerEngine struct {
	*fakeDockerPlatform
	id      string
	failure bool
}

func (p *controlledDockerEngine) EngineIdentity(context.Context) (string, error) {
	if p.failure {
		return "", errors.New("private-daemon-unavailable")
	}
	return p.id, nil
}

func persistedEngine(t *testing.T, c *controllerHandle) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.config.OutputDirectory, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err = json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	value, _ := state["engine_id"].(string)
	return value
}

func TestControllerDaemonIdentityFencesMutationAndRetirement(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(map[bool]string{false: "apply", true: "retirement"}[remove], func(t *testing.T) {
			c, platform, ids := controllerFixture(t)
			engine := &controlledDockerEngine{fakeDockerPlatform: platform, id: "daemon-a"}
			c.platform = engine
			platform.beforeApply = func() {
				if persistedEngine(t, c) != "daemon-a" {
					t.Fatal("first apply preceded durable daemon identity")
				}
			}
			if err := c.Reconcile(context.Background()); err != nil {
				t.Fatal(err)
			}
			if persistedEngine(t, c) != "daemon-a" {
				t.Fatal("daemon identity not bound")
			}
			engine.id = "daemon-b"
			if remove {
				ids.Workloads = nil
			} else {
				ids.Workloads[0].AgentID = "changed-id"
			}
			saveIdentity(t, c.config.IdentityFile, ids)
			if err := c.Reconcile(context.Background()); err == nil || !readControl(t, c).Revoked {
				t.Fatal("changed daemon retained admissions")
			}
			if platform.applies != 1 || len(platform.stopped) != 0 {
				t.Fatal("changed daemon received an apply or scoped stop")
			}
		})
	}
}

func TestControllerDaemonIdentitySurvivesRestartAndRejectsUnknownOldPhysicalState(t *testing.T) {
	c, platform, _ := controllerFixture(t)
	engine := &controlledDockerEngine{fakeDockerPlatform: platform, id: "daemon-a"}
	c.platform = engine
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	config := c.config
	c.Close()
	restarted, err := openController(config, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err = restarted.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if persistedEngine(t, restarted) != "daemon-a" || readControl(t, restarted).Revoked {
		t.Fatal("same-engine restart did not requalify")
	}
	// Existing physical state without an engine proof is not a new installation.
	raw, err := os.ReadFile(filepath.Join(config.OutputDirectory, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	json.Unmarshal(raw, &saved)
	delete(saved, "engine_id")
	raw, _ = json.Marshal(saved)
	restarted.Close()
	os.WriteFile(filepath.Join(config.OutputDirectory, "state.json"), raw, 0600)
	unknown, err := openController(config, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer unknown.Close()
	if err = unknown.Reconcile(context.Background()); err == nil || !readControl(t, unknown).Revoked {
		t.Fatal("unknown previous physical engine silently adopted")
	}
}

func TestUnavailableDaemonCannotAcquireNewBinding(t *testing.T) {
	c, platform, _ := controllerFixture(t)
	c.platform = &controlledDockerEngine{fakeDockerPlatform: platform, failure: true}
	err := c.Reconcile(context.Background())
	if err == nil || strings.Contains(err.Error(), "private-daemon") || !readControl(t, c).Revoked || platform.applies != 0 || persistedEngine(t, c) != "" {
		t.Fatal("unavailable daemon admitted, mutated, bound or leaked diagnostics")
	}
}

func TestDockerStartupCompilerRevisionReplacesOldGenerationWithoutOwnerEdit(t *testing.T) {
	controller, platform, ids := controllerFixture(t)
	ctx := context.Background()
	if err := controller.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	before := controller.state
	owner, err := os.ReadFile(controller.config.IdentityFile)
	if err != nil {
		t.Fatal(err)
	}
	legacyPlan, err := reconciler.BuildHTTPPlan(ids, platform.model, controller.options())
	if err != nil {
		t.Fatal(err)
	}
	// Persist the exact pre-revision input formula, as a previously active
	// controller would have done. Only the compiler changes across this restart.
	controller.state.Input = contract.ShortHash(legacyPlan.InputFingerprint + "|" + platform.digest)
	if err := controller.persist(); err != nil {
		t.Fatal(err)
	}
	platform.beforeApply = func() {
		if !readControl(t, controller).Revoked {
			t.Fatal("compiler upgrade applied before revoking old admission")
		}
	}
	if err := controller.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if platform.applies != 2 || controller.state.Epoch == before.Epoch || controller.state.Generation == before.Generation {
		t.Fatal("new startup compiler reused the old immutable generation")
	}
	after, err := os.ReadFile(controller.config.IdentityFile)
	if err != nil || string(after) != string(owner) {
		t.Fatal("compiler revision required a fake owner identity change")
	}
}

func TestEnvoyControllerStopsDeclaredOriginalsWhenInitialAdoptionPlanFails(t *testing.T) {
	controller, platform, ids := controllerFixture(t)
	delete(platform.model.Services, "worker")
	if err := controller.Reconcile(context.Background()); err == nil {
		t.Fatal("invalid initial plan unexpectedly activated")
	}
	for _, identity := range ids.Workloads {
		_, service, _ := strings.Cut(identity.Reference, "/service:")
		found := false
		for _, stopped := range platform.stopped {
			found = found || stopped == service
		}
		if !found {
			t.Fatalf("failed adoption left original application %s running", service)
		}
	}
	if !readControl(t, controller).Revoked {
		t.Fatal("failed adoption kept activation valid")
	}
}

func TestEnvoyControllerStopsPriorAppsWhenInputRebuildFails(t *testing.T) {
	controller, platform, _ := controllerFixture(t)
	if err := controller.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	prior := append([]string{}, controller.state.Services...)
	if len(prior) == 0 {
		t.Fatal("fixture has no active apps")
	}
	platform.stopped = nil
	delete(platform.model.Services, "worker")
	if err := controller.Reconcile(context.Background()); err == nil {
		t.Fatal("invalid replacement plan unexpectedly activated")
	}
	for _, service := range prior {
		found := false
		for _, stopped := range platform.stopped {
			found = found || stopped == service
		}
		if !found {
			t.Fatalf("input rebuild failure left prior service %s running", service)
		}
	}
	if !readControl(t, controller).Revoked {
		t.Fatal("failed replacement kept activation valid")
	}
}

func TestSharedMembershipFencesPreviousSingleSource(t *testing.T) {
	c, platform, ids := controllerFixture(t)
	if err := c.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	ids.Workloads[0].AgentID = ""
	ids.Workloads[0].AgentIDs = map[string]string{"supervisor": "a", "worker": "b"}
	saveIdentity(t, c.config.IdentityFile, ids)
	err := c.Reconcile(context.Background())
	if err == nil || !strings.Contains(err.Error(), "per-interaction") || platform.applies != 1 || !readControl(t, c).Revoked {
		t.Fatalf("shared source activated or prior lease retained: %v", err)
	}
}
