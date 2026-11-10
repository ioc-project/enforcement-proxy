// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
)

// Controller fixtures retain their supplied configuration and driver, while
// reading observed state from the controller's actual durable JSON protocol.
type controllerState struct {
	EngineID     string   `json:"engine_id,omitempty"`
	Installation string   `json:"installation"`
	Epoch        string   `json:"epoch"`
	Input        string   `json:"input"`
	Generation   string   `json:"generation"`
	Physical     string   `json:"physical"`
	Phase        string   `json:"phase"`
	Revision     uint64   `json:"revision"`
	Services     []string `json:"services"`
}
type controllerHandle struct {
	*reconciler.DockerController
	config   reconciler.DockerSetup
	platform reconciler.DockerPlatform
	state    controllerState
}
type platformHandle struct{ owner *controllerHandle }

func (p platformHandle) EngineIdentity(ctx context.Context) (string, error) {
	return p.owner.platform.EngineIdentity(ctx)
}
func (p platformHandle) Model(ctx context.Context) (reconciler.ComposeModel, string, error) {
	return p.owner.platform.Model(ctx)
}
func (p platformHandle) Apply(ctx context.Context, plan reconciler.HTTPPlan, path string, retired []string) error {
	return p.owner.platform.Apply(ctx, plan, path, retired)
}
func (p platformHandle) Verify(ctx context.Context, plan reconciler.HTTPPlan) (string, error) {
	return p.owner.platform.Verify(ctx, plan)
}
func (p platformHandle) Stop(ctx context.Context, services []string) error {
	return p.owner.platform.Stop(ctx, services)
}
func openController(config reconciler.DockerSetup, platform reconciler.DockerPlatform) (*controllerHandle, error) {
	c := &controllerHandle{config: config, platform: platform}
	selected := platform
	if _, native := platform.(*reconciler.DockerRuntime); !native {
		selected = platformHandle{owner: c}
	}
	actual, err := reconciler.OpenDockerController(config, selected)
	if err != nil {
		return nil, err
	}
	c.DockerController = actual
	if err = c.refresh(); err != nil {
		actual.Close()
		return nil, err
	}
	return c, nil
}
func (c *controllerHandle) refresh() error {
	raw, err := os.ReadFile(filepath.Join(c.config.OutputDirectory, "state.json"))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &c.state)
}
func (c *controllerHandle) Reconcile(ctx context.Context) error {
	err := c.DockerController.Reconcile(ctx)
	stateErr := c.refresh()
	if err != nil {
		return err
	}
	return stateErr
}
func (c *controllerHandle) options() reconciler.EnvoyOptions {
	return reconciler.EnvoyOptions{Installation: c.config.Installation, Epoch: c.state.Epoch, GatewayService: c.config.GatewayService, GatewayHost: c.config.GatewayHost, ListenerPort: c.config.ListenerPort, OutputDirectory: c.config.OutputDirectory}
}
func (c *controllerHandle) persist() error {
	c.DockerController.Close()
	if err := artifactfs.AtomicJSON(filepath.Join(c.config.OutputDirectory, "state.json"), c.state, 0600); err != nil {
		return err
	}
	reopened, err := openController(c.config, c.platform)
	if err != nil {
		return err
	}
	*c = *reopened
	return nil
}

// Supervisor fixtures observe injected Run invocations and their completion
// channels; persisted inventory is decoded independently from the public journal.
type observedWorker struct {
	config reconciler.DockerSetup
	done   chan struct{}
}
type supervisorJournal struct {
	Version        int                      `json:"version"`
	Configurations []reconciler.DockerSetup `json:"configurations"`
	Pending        []reconciler.DockerSetup `json:"pending_retirement"`
}
type installationSupervisor struct {
	t                 *testing.T
	journalPath       string
	run               func(context.Context, reconciler.DockerSetup, func(string, error)) error
	retire            func(context.Context, reconciler.DockerSetup) error
	report            func(string, error)
	known             map[string]reconciler.DockerSetup
	pendingRetirement map[string]reconciler.DockerSetup
	workers           map[string]observedWorker
	actual            *reconciler.InstallationSupervisor
	mu                sync.Mutex
	observed          map[string]observedWorker
	changed           chan struct{}
}

func (s *installationSupervisor) persist() error {
	if s.journalPath == "" {
		s.journalPath = filepath.Join(s.t.TempDir(), "journal.json")
	}
	journal := supervisorJournal{Version: 1, Configurations: []reconciler.DockerSetup{}, Pending: []reconciler.DockerSetup{}}
	for _, c := range s.known {
		journal.Configurations = append(journal.Configurations, c)
	}
	for _, c := range s.pendingRetirement {
		journal.Pending = append(journal.Pending, c)
	}
	return artifactfs.AtomicJSON(s.journalPath, journal, 0600)
}
func (s *installationSupervisor) init() error {
	if s.actual != nil {
		return nil
	}
	if s.journalPath == "" {
		s.journalPath = filepath.Join(s.t.TempDir(), "journal.json")
	}
	if s.known != nil || s.pendingRetirement != nil {
		if err := s.persist(); err != nil {
			return err
		}
	}
	s.observed = map[string]observedWorker{}
	s.changed = make(chan struct{}, 32)
	run := func(ctx context.Context, c reconciler.DockerSetup, report func(string, error)) error {
		done := make(chan struct{})
		s.mu.Lock()
		s.observed[c.Installation] = observedWorker{c, done}
		s.mu.Unlock()
		select {
		case s.changed <- struct{}{}:
		default:
		}
		defer func() {
			s.mu.Lock()
			delete(s.observed, c.Installation)
			close(done)
			s.mu.Unlock()
			select {
			case s.changed <- struct{}{}:
			default:
			}
		}()
		if s.run == nil {
			<-ctx.Done()
			return nil
		}
		return s.run(ctx, c, report)
	}
	retire := s.retire
	if retire == nil {
		retire = func(context.Context, reconciler.DockerSetup) error { return nil }
	}
	s.actual = reconciler.NewInstallationSupervisor(reconciler.SupervisorOptions{JournalPath: s.journalPath, Run: run, Retire: retire, Report: s.report})
	return s.actual.Restore()
}
func (s *installationSupervisor) readJournal() error {
	s.known = map[string]reconciler.DockerSetup{}
	s.pendingRetirement = map[string]reconciler.DockerSetup{}
	raw, err := os.ReadFile(s.journalPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var journal supervisorJournal
	if err = json.Unmarshal(raw, &journal); err != nil {
		return err
	}
	for _, c := range journal.Configurations {
		s.known[c.Installation] = c
	}
	for _, c := range journal.Pending {
		s.pendingRetirement[c.Installation] = c
	}
	return nil
}
func (s *installationSupervisor) refresh(unavailable map[string]string, await bool) error {
	if err := s.readJournal(); err != nil {
		return err
	}
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		s.workers = map[string]observedWorker{}
		for id, w := range s.observed {
			s.workers[id] = w
		}
		s.mu.Unlock()
		ready := true
		if await {
			for id, c := range s.known {
				if _, pending := s.pendingRetirement[id]; pending {
					continue
				}
				if _, blocked := unavailable[filepath.Dir(c.OutputDirectory)]; blocked {
					continue
				}
				if _, exists := s.workers[id]; !exists {
					ready = false
				}
			}
		}
		if ready {
			return nil
		}
		select {
		case <-s.changed:
		case <-deadline.C:
			return errors.New("injected worker did not start")
		}
	}
}
func (s *installationSupervisor) restore() error {
	if err := s.init(); err != nil {
		return err
	}
	if err := s.actual.Restore(); err != nil {
		return err
	}
	return s.refresh(nil, false)
}
func (s *installationSupervisor) update(ctx context.Context, configs []reconciler.DockerSetup) error {
	if err := s.init(); err != nil {
		return err
	}
	err := s.actual.Update(ctx, configs)
	observed := s.refresh(nil, true)
	if err != nil {
		return err
	}
	return observed
}
func (s *installationSupervisor) updateObserved(ctx context.Context, input reconciler.DockerSetupObservation) error {
	if err := s.init(); err != nil {
		return err
	}
	err := s.actual.UpdateObserved(ctx, input)
	observed := s.refresh(input.Unavailable, true)
	if err != nil {
		return err
	}
	return observed
}
func (s *installationSupervisor) suspend() {
	if s.actual == nil {
		return
	}
	s.actual.Suspend()
	if err := s.refresh(nil, false); err != nil {
		s.t.Fatal(err)
	}
}
func (s *installationSupervisor) suspendOnError(err error) {
	s.actual.SuspendOnError(err)
	if err := s.refresh(nil, false); err != nil {
		s.t.Fatal(err)
	}
}
func validSupervisorConfig(t *testing.T, id, project, directory string) reconciler.DockerSetup {
	t.Helper()
	return reconciler.DockerSetup{Version: 1, Bootstrap: "posix", Adapter: "envoy", Installation: id, Project: project, ProjectDirectory: t.TempDir(), Files: []string{"/compose.yaml"}, IdentityFile: "/identities.json", OutputDirectory: directory, GatewayService: "gateway", GatewayHost: "gateway", ListenerPort: 8444}
}
