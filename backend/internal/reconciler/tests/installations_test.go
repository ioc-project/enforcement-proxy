// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func TestInstallationJournalRecoversRetirementAcrossProcessRestart(t *testing.T) {
	c, _, _ := controllerFixture(t)
	config := c.config
	c.Close()
	path := filepath.Join(t.TempDir(), "installations.json")
	before := installationSupervisor{t: t, journalPath: path, known: map[string]reconciler.DockerSetup{config.Installation: config}, pendingRetirement: map[string]reconciler.DockerSetup{config.Installation: config}}
	if err := before.persist(); err != nil {
		t.Fatal(err)
	}
	retired := 0
	restarted := installationSupervisor{t: t, journalPath: path, retire: func(_ context.Context, got reconciler.DockerSetup) error {
		if got.Installation != config.Installation {
			t.Fatal("different installation selected")
		}
		retired++
		return nil
	}}
	if err := restarted.restore(); err != nil {
		t.Fatal(err)
	}
	if err := restarted.update(context.Background(), []reconciler.DockerSetup{}); err != nil {
		t.Fatal(err)
	}
	if retired != 1 || len(restarted.known) != 0 || len(restarted.pendingRetirement) != 0 {
		t.Fatal("pending removal lost or resurrected")
	}
	final := installationSupervisor{t: t, journalPath: path}
	if err := final.restore(); err != nil {
		t.Fatal(err)
	}
	if len(final.known) != 0 || len(final.pendingRetirement) != 0 {
		t.Fatal("retired installation restored from cache")
	}
}

func TestInstallationSupervisorIndependentWorkersAndAuthoritativeRetirement(t *testing.T) {
	started := make(chan string, 8)
	stopped := make(chan string, 8)
	retired := []string{}
	supervisor := installationSupervisor{t: t, run: func(ctx context.Context, c reconciler.DockerSetup, _ func(string, error)) error {
		started <- c.Installation
		<-ctx.Done()
		stopped <- c.Installation
		return nil
	}, retire: func(_ context.Context, c reconciler.DockerSetup) error {
		retired = append(retired, c.Installation)
		return nil
	}}
	defer supervisor.suspend()
	ctx := context.Background()
	receive := func(ch <-chan string) string {
		select {
		case value := <-ch:
			return value
		case <-time.After(time.Second):
			t.Fatal("worker did not respond")
			return ""
		}
	}
	one := reconciler.DockerSetup{Installation: "one"}
	two := reconciler.DockerSetup{Installation: "two"}
	if err := supervisor.update(ctx, []reconciler.DockerSetup{one, two}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{receive(started): true, receive(started): true}
	if !seen["one"] || !seen["two"] {
		t.Fatal("workers not independent")
	}
	if err := supervisor.update(ctx, []reconciler.DockerSetup{one, two}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
		t.Fatal("unchanged setup restarted")
	default:
	}
	two.Adapter = "openshell"
	if err := supervisor.update(ctx, []reconciler.DockerSetup{one, two}); err != nil {
		t.Fatal(err)
	}
	if receive(stopped) != "two" || receive(started) != "two" || len(retired) != 1 || retired[0] != "two" {
		t.Fatal("update did not fence and retire only changed installation")
	}
	supervisor.suspend()
	receive(stopped)
	receive(stopped)
	if len(retired) != 1 {
		t.Fatal("observation loss inferred deletion")
	}
	if err := supervisor.update(ctx, []reconciler.DockerSetup{one}); err != nil {
		t.Fatal(err)
	}
	receive(started)
	if err := supervisor.update(ctx, []reconciler.DockerSetup{}); err != nil {
		t.Fatal(err)
	}
	receive(stopped)
	if len(retired) != 3 || retired[1] != "two" || retired[2] != "one" {
		t.Fatal("explicit removal was not retired")
	}
}

func TestInstallationSupervisorFailedRetirementCannotStartReplacement(t *testing.T) {
	started := make(chan struct{}, 4)
	fail := false
	supervisor := installationSupervisor{t: t, run: func(ctx context.Context, _ reconciler.DockerSetup, _ func(string, error)) error {
		started <- struct{}{}
		<-ctx.Done()
		return nil
	}, retire: func(context.Context, reconciler.DockerSetup) error {
		if fail {
			return errors.New("stop failed")
		}
		return nil
	}}
	defer supervisor.suspend()
	ctx := context.Background()
	config := reconciler.DockerSetup{Installation: "one"}
	if err := supervisor.update(ctx, []reconciler.DockerSetup{config}); err != nil {
		t.Fatal(err)
	}
	<-started
	fail = true
	config.Adapter = "openshell"
	for i := 0; i < 2; i++ {
		if supervisor.update(ctx, []reconciler.DockerSetup{config}) == nil {
			t.Fatal("failed retirement allowed replacement")
		}
	}
	select {
	case <-started:
		t.Fatal("replacement started while retirement failed")
	default:
	}
	fail = false
	if err := supervisor.update(ctx, []reconciler.DockerSetup{config}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("replacement did not recover")
	}
}

func TestInstallationSupervisorRetirementFailurePreservesIndependentProgressAndDurableRetry(t *testing.T) {
	c, _, _ := controllerFixture(t)
	one := c.config
	c.Close()
	two := one
	two.Installation = "healthy"
	two.Project = "healthy"
	two.OutputDirectory = filepath.Join(t.TempDir(), "healthy")
	three := two
	three.Installation = "new"
	three.Project = "new"
	three.OutputDirectory = filepath.Join(t.TempDir(), "new")
	started := make(chan string, 8)
	failure := errors.New("Docker stop failed")
	attempts := 0
	failing := true
	supervisor := installationSupervisor{t: t,
		journalPath: filepath.Join(t.TempDir(), "installations.json"),
		run: func(ctx context.Context, config reconciler.DockerSetup, _ func(string, error)) error {
			started <- config.Installation
			<-ctx.Done()
			return nil
		},
		retire: func(context.Context, reconciler.DockerSetup) error {
			attempts++
			if failing {
				return failure
			}
			return nil
		},
	}
	defer supervisor.suspend()
	ctx := context.Background()
	if err := supervisor.update(ctx, []reconciler.DockerSetup{one, two}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("workers did not start")
		}
	}
	healthyDone := supervisor.workers[two.Installation].done
	replacement := one
	replacement.GatewayService = "replacement-gateway"
	for range 2 {
		err := supervisor.update(ctx, []reconciler.DockerSetup{replacement, two, three})
		if !errors.Is(err, failure) {
			t.Fatalf("retirement failure lost: %v", err)
		}
		supervisor.suspendOnError(err)
		if supervisor.workers[two.Installation].done != healthyDone {
			t.Fatal("healthy worker replaced")
		}
		select {
		case <-healthyDone:
			t.Fatal("healthy worker stopped")
		default:
		}
		if _, running := supervisor.workers[one.Installation]; running {
			t.Fatal("replacement started before retirement")
		}
		if _, running := supervisor.workers[three.Installation]; !running {
			t.Fatal("retirement failure prevented independent installation")
		}
		restored := installationSupervisor{t: t, journalPath: supervisor.journalPath}
		if err := restored.restore(); err != nil {
			t.Fatal(err)
		}
		if restored.pendingRetirement[one.Installation].GatewayService != one.GatewayService || restored.known[one.Installation].GatewayService != one.GatewayService {
			t.Fatal("failed retirement lost durable original scope")
		}
	}
	if attempts != 2 {
		t.Fatalf("retirement attempts = %d, want 2", attempts)
	}
	failing = false
	if err := supervisor.update(ctx, []reconciler.DockerSetup{replacement, two, three}); err != nil {
		t.Fatal(err)
	}
	if attempts != 3 || len(supervisor.pendingRetirement) != 0 {
		t.Fatal("successful retry did not clear retirement")
	}
	if worker, exists := supervisor.workers[one.Installation]; !exists || worker.config.GatewayService != replacement.GatewayService {
		t.Fatal("replacement did not start after successful retirement")
	}
	if supervisor.workers[two.Installation].done != healthyDone {
		t.Fatal("retry replaced healthy worker")
	}
}

func TestInstallationSupervisorSharedAuthorityFailureSuspendsAllWorkers(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "corrupt"}[corrupt], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "manifest.json")
			if corrupt {
				if err := os.WriteFile(path, []byte("{invalid manifest"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			supervisor := installationSupervisor{t: t, run: func(ctx context.Context, _ reconciler.DockerSetup, _ func(string, error)) error {
				<-ctx.Done()
				return nil
			}}
			defer supervisor.suspend()
			if err := supervisor.update(context.Background(), []reconciler.DockerSetup{{Installation: "one"}, {Installation: "two"}}); err != nil {
				t.Fatal(err)
			}
			_, err := reconciler.ObserveDockerSetup(path)
			if err == nil {
				t.Fatal("invalid shared authority accepted")
			}
			supervisor.suspendOnError(err)
			if len(supervisor.workers) != 0 || len(supervisor.known) != 2 {
				t.Fatal("shared authority failure failed to suspend all workers and retain inventory")
			}
		})
	}
}

func TestInstallationSupervisorPendingRetirementReservesPreviousScope(t *testing.T) {
	for _, reuse := range []string{"installation", "project", "directory", "nested-directory"} {
		t.Run(reuse, func(t *testing.T) {
			old := validSupervisorConfig(t, "old", "old-project", filepath.Join(t.TempDir(), "old"))
			next := validSupervisorConfig(t, "new", "new-project", filepath.Join(t.TempDir(), "new"))
			switch reuse {
			case "installation":
				next.Installation = old.Installation
			case "project":
				next.Project = old.Project
			case "directory":
				next.OutputDirectory = old.OutputDirectory
			case "nested-directory":
				next.OutputDirectory = filepath.Join(old.OutputDirectory, "nested")
			}
			supervisor := installationSupervisor{t: t,
				known:             map[string]reconciler.DockerSetup{old.Installation: old},
				pendingRetirement: map[string]reconciler.DockerSetup{old.Installation: old},
				retire:            func(context.Context, reconciler.DockerSetup) error { return errors.New("stop failed") },
				run: func(ctx context.Context, _ reconciler.DockerSetup, _ func(string, error)) error {
					<-ctx.Done()
					return nil
				},
			}
			defer supervisor.suspend()
			if supervisor.update(context.Background(), []reconciler.DockerSetup{next}) == nil {
				t.Fatal("retirement failure not reported")
			}
			if len(supervisor.workers) != 0 {
				t.Fatal("pending retirement allowed overlapping replacement")
			}
		})
	}
}
