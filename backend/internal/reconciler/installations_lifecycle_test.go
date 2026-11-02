package reconciler

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestInstallationJournalRecoversRetirementAcrossProcessRestart(t *testing.T) {
	c, _, _ := controllerFixture(t)
	config := c.config
	c.Close()
	path := filepath.Join(t.TempDir(), "installations.json")
	before := installationSupervisor{journalPath: path, known: map[string]DockerSetup{config.Installation: config}, pendingRetirement: map[string]DockerSetup{config.Installation: config}}
	if err := before.persist(); err != nil {
		t.Fatal(err)
	}
	retired := 0
	restarted := installationSupervisor{journalPath: path, retire: func(_ context.Context, got DockerSetup) error {
		if got.Installation != config.Installation {
			t.Fatal("different installation selected")
		}
		retired++
		return nil
	}}
	if err := restarted.restore(); err != nil {
		t.Fatal(err)
	}
	if err := restarted.update(context.Background(), []DockerSetup{}); err != nil {
		t.Fatal(err)
	}
	if retired != 1 || len(restarted.known) != 0 || len(restarted.pendingRetirement) != 0 {
		t.Fatal("pending removal lost or resurrected")
	}
	final := installationSupervisor{journalPath: path}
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
	supervisor := installationSupervisor{run: func(ctx context.Context, c DockerSetup, _ func(string, error)) error {
		started <- c.Installation
		<-ctx.Done()
		stopped <- c.Installation
		return nil
	}, retire: func(_ context.Context, c DockerSetup) error { retired = append(retired, c.Installation); return nil }}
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
	one := DockerSetup{Installation: "one"}
	two := DockerSetup{Installation: "two"}
	if err := supervisor.update(ctx, []DockerSetup{one, two}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{receive(started): true, receive(started): true}
	if !seen["one"] || !seen["two"] {
		t.Fatal("workers not independent")
	}
	if err := supervisor.update(ctx, []DockerSetup{one, two}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
		t.Fatal("unchanged setup restarted")
	default:
	}
	two.Adapter = "shadi"
	if err := supervisor.update(ctx, []DockerSetup{one, two}); err != nil {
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
	if err := supervisor.update(ctx, []DockerSetup{one}); err != nil {
		t.Fatal(err)
	}
	receive(started)
	if err := supervisor.update(ctx, []DockerSetup{}); err != nil {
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
	supervisor := installationSupervisor{run: func(ctx context.Context, _ DockerSetup, _ func(string, error)) error {
		started <- struct{}{}
		<-ctx.Done()
		return nil
	}, retire: func(context.Context, DockerSetup) error {
		if fail {
			return errors.New("stop failed")
		}
		return nil
	}}
	defer supervisor.suspend()
	ctx := context.Background()
	config := DockerSetup{Installation: "one"}
	if err := supervisor.update(ctx, []DockerSetup{config}); err != nil {
		t.Fatal(err)
	}
	<-started
	fail = true
	config.Adapter = "shadi"
	for i := 0; i < 2; i++ {
		if supervisor.update(ctx, []DockerSetup{config}) == nil {
			t.Fatal("failed retirement allowed replacement")
		}
	}
	select {
	case <-started:
		t.Fatal("replacement started while retirement failed")
	default:
	}
	fail = false
	if err := supervisor.update(ctx, []DockerSetup{config}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("replacement did not recover")
	}
}
