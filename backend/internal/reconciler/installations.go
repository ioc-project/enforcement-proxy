// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
)

// LoadDockerInstallations compiles a private launcher enrollment receipt from
// current installation inputs. Resolved internal plans are also accepted by
// trusted integration callers. An explicit empty desired list requests retirement.
func LoadDockerInstallations(path string) ([]DockerSetup, error) {
	raw, err := readDockerSetup(path)
	if err != nil {
		return nil, err
	}
	return decodeDockerInstallations(raw)
}
func readDockerSetup(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func decodeDockerInstallations(raw []byte) ([]DockerSetup, error) {
	var err error
	var fields map[string]json.RawMessage
	if err = contract.StrictJSON(raw, &fields); err != nil {
		return nil, errors.New("invalid installation configuration")
	}
	var configs []DockerSetup
	if _, enrolled := fields["deployments"]; enrolled {
		configs, err = compileDockerDeployments(raw)
		if err != nil {
			return nil, err
		}
	} else if _, multiple := fields["installations"]; multiple {
		var manifest struct {
			Version        int           `json:"version"`
			StateDirectory string        `json:"state_directory,omitempty"`
			Installations  []DockerSetup `json:"installations"`
		}
		if err = contract.StrictJSON(raw, &manifest); err != nil || manifest.Version != 1 || manifest.Installations == nil {
			return nil, errors.New("invalid versioned installation manifest")
		}
		configs = manifest.Installations
		if manifest.StateDirectory != "" && (!filepath.IsAbs(manifest.StateDirectory) || filepath.Clean(manifest.StateDirectory) != manifest.StateDirectory || manifest.StateDirectory == "/") {
			return nil, errors.New("invalid supervisor state_directory")
		}
		for i := range configs {
			configs[i].StateDirectory = manifest.StateDirectory
		}
	} else {
		var config DockerSetup
		if err = contract.StrictJSON(raw, &config); err != nil {
			return nil, errors.New("invalid installation setup")
		}
		configs = []DockerSetup{config}
	}
	if err := validateDockerInstallations(configs); err != nil {
		return nil, err
	}
	return configs, nil
}

func validateDockerInstallations(configs []DockerSetup) error {
	var err error
	if len(configs) > 256 {
		return errors.New("installation limit exceeded")
	}
	for i := range configs {
		if err = configs[i].Validate(); err != nil {
			return err
		}
		for _, previous := range configs[:i] {
			if previous.Installation == configs[i].Installation || contract.PathContains(previous.OutputDirectory, configs[i].OutputDirectory) || contract.PathContains(configs[i].OutputDirectory, previous.OutputDirectory) {
				return errors.New("installations require distinct identities and disjoint state directories")
			}
			if previous.Project == configs[i].Project {
				return errors.New("each Compose project requires one authoritative installation")
			}
		}
	}
	return nil
}

func DockerSetupSnapshot(path string) ([]DockerSetup, string, error) {
	observed, err := ObserveDockerSetup(path)
	if err != nil {
		return nil, "", err
	}
	if len(observed.Unavailable) > 0 {
		return nil, "", errInstallationEnvironment
	}
	return observed.Configs, observed.StateDirectory, nil
}

type installationWorker struct {
	config DockerSetup
	cancel context.CancelFunc
	done   chan struct{}
}
type InstallationSupervisor struct {
	workers           map[string]installationWorker
	pendingRetirement map[string]DockerSetup
	known             map[string]DockerSetup
	journalPath       string
	run               func(context.Context, DockerSetup, func(string, error)) error
	retire            func(context.Context, DockerSetup) error
	report            func(string, error)
}

type installationJournal struct {
	Version        int           `json:"version"`
	Configurations []DockerSetup `json:"configurations"`
	Pending        []DockerSetup `json:"pending_retirement"`
}

// Retirement failures retain their installation scope. Shared authority and
// journal failures suspend the whole supervisor.
type installationRetirementError struct{ error }

func (e *installationRetirementError) Unwrap() error { return e.error }

func (s *InstallationSupervisor) persist() error {
	if s.journalPath == "" {
		return nil
	}
	journal := installationJournal{Version: 1, Configurations: []DockerSetup{}, Pending: []DockerSetup{}}
	for _, id := range contract.SortedNames(s.known) {
		journal.Configurations = append(journal.Configurations, s.known[id])
	}
	for _, id := range contract.SortedNames(s.pendingRetirement) {
		journal.Pending = append(journal.Pending, s.pendingRetirement[id])
	}
	return artifactfs.AtomicJSON(s.journalPath, journal, 0600)
}
func (s *InstallationSupervisor) Restore() error {
	s.known = map[string]DockerSetup{}
	s.pendingRetirement = map[string]DockerSetup{}
	raw, err := os.ReadFile(s.journalPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var journal installationJournal
	if err = contract.StrictJSON(raw, &journal); err != nil || journal.Version != 1 || journal.Configurations == nil || journal.Pending == nil {
		return errors.New("invalid durable supervisor journal; recovery required")
	}
	for _, config := range journal.Configurations {
		if err = config.Validate(); err != nil {
			return err
		}
		if _, exists := s.known[config.Installation]; exists {
			return errors.New("duplicate durable installation")
		}
		s.known[config.Installation] = config
	}
	for _, config := range journal.Pending {
		if err = config.Validate(); err != nil {
			return err
		}
		if _, exists := s.pendingRetirement[config.Installation]; exists {
			return errors.New("duplicate durable retirement")
		}
		s.pendingRetirement[config.Installation] = config
	}
	return nil
}

func (s *InstallationSupervisor) stop(id string) {
	worker := s.workers[id]
	worker.cancel()
	<-worker.done
	delete(s.workers, id)
}
func (s *InstallationSupervisor) Suspend() {
	for id := range s.workers {
		s.stop(id)
	}
}

func (s *InstallationSupervisor) SuspendOnError(err error) {
	var retirementError *installationRetirementError
	if errors.As(err, &retirementError) {
		return // Each failed installation was stopped and reported individually.
	}
	s.Suspend()
	if s.report != nil {
		s.report("Suspended", err)
	}
}
func (s *InstallationSupervisor) Update(ctx context.Context, configs []DockerSetup) error {
	return s.updateAvailable(ctx, configs, nil)
}
func (s *InstallationSupervisor) updateAvailable(ctx context.Context, configs []DockerSetup, unavailable map[string]string) error {
	if s.workers == nil {
		s.workers = map[string]installationWorker{}
	}
	if s.pendingRetirement == nil {
		s.pendingRetirement = map[string]DockerSetup{}
	}
	if s.known == nil {
		s.known = map[string]DockerSetup{}
	}
	desired := map[string]DockerSetup{}
	for _, config := range configs {
		desired[config.Installation] = config
	}
	// An unavailable authority still reserves its last qualified scope. Another
	// enrollment cannot borrow that installation/project while it is suspended.
	if len(unavailable) > 0 {
		reserved := append([]DockerSetup{}, configs...)
		for _, previous := range s.known {
			if _, blocked := unavailable[filepath.Dir(previous.OutputDirectory)]; blocked {
				reserved = append(reserved, previous)
			}
		}
		if err := validateDockerInstallations(reserved); err != nil {
			return err
		}
	}
	for id, previous := range s.known {
		if _, pending := s.pendingRetirement[id]; pending {
			continue
		}
		if _, blocked := unavailable[filepath.Dir(previous.OutputDirectory)]; blocked {
			if _, running := s.workers[id]; running {
				s.stop(id)
			}
			continue
		}
		config, exists := desired[id]
		if exists && reflect.DeepEqual(config, previous) {
			continue
		}
		s.pendingRetirement[id] = previous
		if err := s.persist(); err != nil {
			return err
		}
		if _, running := s.workers[id]; running {
			s.stop(id)
		}
	}
	var retirementErrors []error
	for id, previous := range s.pendingRetirement {
		if _, running := s.workers[id]; running {
			s.stop(id)
		}
		if err := s.retire(ctx, previous); err != nil {
			failure := fmt.Errorf("retire installation %s: %w", id, err)
			retirementErrors = append(retirementErrors, failure)
			if s.report != nil {
				s.report(id+"/Suspended", failure)
			}
			continue
		}
		delete(s.pendingRetirement, id)
		delete(s.known, id)
		if err := s.persist(); err != nil {
			return err
		}
	}
startDesired:
	for id, config := range desired {
		if _, exists := s.workers[id]; exists {
			continue
		}
		// A failed retirement reserves the old physical scope even when a
		// new enrollment changes its logical installation identity.
		for _, previous := range s.pendingRetirement {
			if id == previous.Installation || config.Project == previous.Project || contract.PathContains(config.OutputDirectory, previous.OutputDirectory) || contract.PathContains(previous.OutputDirectory, config.OutputDirectory) {
				continue startDesired
			}
		}
		s.known[id] = config
		if err := s.persist(); err != nil {
			return err
		}
		workerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		s.workers[id] = installationWorker{config, cancel, done}
		go func(config DockerSetup) {
			defer close(done)
			report := func(phase string, err error) {
				if s.report != nil {
					s.report(config.Installation+"/"+phase, err)
				}
			}
			for workerCtx.Err() == nil {
				err := s.run(workerCtx, config, report)
				if workerCtx.Err() != nil {
					return
				}
				report("Suspended", err)
				timer := time.NewTimer(5 * time.Second)
				select {
				case <-workerCtx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}(config)
	}
	if len(retirementErrors) > 0 {
		return &installationRetirementError{errors.Join(retirementErrors...)}
	}
	return nil
}

func RetireDockerInstallation(ctx context.Context, config DockerSetup) error {
	if _, err := os.Stat(filepath.Join(config.OutputDirectory, "state.json")); errors.Is(err, os.ErrNotExist) {
		for _, name := range []string{"generations", materializer.OpenShellGenerations, "openshell", "control"} {
			if _, err := os.Stat(filepath.Join(config.OutputDirectory, name)); !errors.Is(err, os.ErrNotExist) {
				return errors.New("owned runtime lost its durable state; recovery required")
			}
		}
		return nil
	}
	platform := &DockerRuntime{Setup: config}
	c, err := OpenDockerController(config, platform)
	if err != nil {
		return err
	}
	defer c.Close()
	c.state.Phase = "Suspended"
	if err = c.publish(true, time.Now()); err != nil {
		return err
	}
	if err = c.qualifyEngine(ctx); err != nil {
		return err
	}
	services := append(append([]string{}, c.state.Services...), config.GatewayService)
	if err = platform.Stop(ctx, services); err != nil {
		return err
	}
	c.state.Phase = "Retired"
	c.state.Services = nil
	c.state.Input = ""
	c.state.Physical = ""
	return c.persist()
}

// RunDockerSetupFile supervises independent MAS workers. Setup edits and
// removals are authoritative only after a complete, valid manifest read.
// Invalid parent input cancels all admissions. An unavailable independent leaf
// cancels only its worker and preserves its durable retirement inventory.
func RunDockerSetupFile(ctx context.Context, path string, report func(string, error)) error {
	return runDockerSetupFile(ctx, path, report, false)
}
func RetireDockerSetupFile(ctx context.Context, path string, report func(string, error)) error {
	return runDockerSetupFile(ctx, path, report, true)
}
func runDockerSetupFile(ctx context.Context, path string, report func(string, error), retire bool) error {
	observed, err := ObserveDockerSetup(path)
	if err != nil {
		return err
	}
	stateDirectory := observed.StateDirectory
	supervisor := NewInstallationSupervisor(SupervisorOptions{Run: RunDockerController, Retire: RetireDockerInstallation, Report: report})
	if err = os.MkdirAll(stateDirectory, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(stateDirectory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid supervisor state directory")
	}
	if err = os.Chmod(stateDirectory, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(stateDirectory, "supervisor.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another supervisor owns this installation manifest")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	supervisor.journalPath = filepath.Join(stateDirectory, "installations.json")
	if err = supervisor.Restore(); err != nil {
		return err
	}
	if retire {
		if len(supervisor.known) == 0 {
			for _, config := range observed.Configs {
				supervisor.known[config.Installation] = config
			}
		}
		if err = supervisor.Update(ctx, []DockerSetup{}); err != nil {
			return err
		}
		if report != nil {
			report("Retired", nil)
		}
		return nil
	}
	defer supervisor.Suspend()
	for {
		if err == nil {
			err = supervisor.UpdateObserved(ctx, observed)
			if err == nil && len(observed.Configs) == 0 && len(observed.Unavailable) == 0 && report != nil {
				report("Retired", nil)
			}
		}
		if err != nil {
			supervisor.SuspendOnError(err)
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		observed, err = ObserveDockerSetup(path)
		if err == nil && observed.StateDirectory != stateDirectory {
			err = errors.New("supervisor state_directory is immutable; explicit state recovery required")
		}
	}
}

// SupervisorOptions binds the worker lifecycle and durable journal to this supervisor.
type SupervisorOptions struct {
	JournalPath string
	Run         func(context.Context, DockerSetup, func(string, error)) error
	Retire      func(context.Context, DockerSetup) error
	Report      func(string, error)
}

// NewInstallationSupervisor binds a journal and lifecycle handlers; Restore loads
// durable inventory before the first authoritative update.
func NewInstallationSupervisor(options SupervisorOptions) *InstallationSupervisor {
	return &InstallationSupervisor{journalPath: options.JournalPath, run: options.Run, retire: options.Retire, report: options.Report}
}
