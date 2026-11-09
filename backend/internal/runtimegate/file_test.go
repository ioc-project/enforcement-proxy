// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestAtomicRenewalPreservesHeldAdmissionOnCoherentFilesystem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.json")
	state := State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
	publish := func(value State) error {
		body, err := json.Marshal(value)
		if err == nil {
			err = os.WriteFile(path+".pending", body, 0600)
		}
		if err == nil {
			err = os.Rename(path+".pending", path)
		}
		return err
	}
	if err := publish(state); err != nil {
		t.Fatal(err)
	}
	gate, err := NewFile(path, state.Epoch, state.Generation)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := Begin(gate)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 100; i++ {
			state.Revision++
			state.ExpiresAt = time.Now().Add(20 * time.Second)
			if err := publish(state); err != nil {
				done <- err
				return
			}
			time.Sleep(time.Millisecond)
		}
		done <- nil
	}()
	ticker := time.NewTicker(200 * time.Microsecond)
	defer ticker.Stop()
	var firstError error
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			if firstError != nil {
				t.Fatal(firstError)
			}
			if err := admission.Check(gate); err != nil {
				t.Fatal(err)
			}
			return
		case <-ticker.C:
			if err := admission.Check(gate); err != nil && firstError == nil {
				firstError = fmt.Errorf("atomic renewal invalidated the original unexpired admission: %w", err)
			}
		}
	}
}

func TestFileGateDiagnosticsExcludePrivateControlData(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	g, _, _ := gateFixture(t)
	if err := os.WriteFile(g.path, []byte("private-invalid-content"), 0600); err != nil {
		t.Fatal(err)
	}
	if g.Check() == nil {
		t.Fatal("malformed control was accepted")
	}
	if strings.Contains(output.String(), g.path) || strings.Contains(output.String(), "private-invalid-content") {
		t.Fatal("private control data leaked")
	}
	var event map[string]any
	if json.Unmarshal(output.Bytes(), &event) != nil || event["stage"] != "runtime_activation.invalid" || event["cause"] != "decode" {
		t.Fatalf("missing safe observation category: %s", output.String())
	}
}

type testClock struct {
	wall    time.Time
	elapsed time.Duration
}

func (c *testClock) sample() (time.Time, time.Duration) { return c.wall, c.elapsed }

func gateFixture(t *testing.T) (*FileGate, *testClock, State) {
	t.Helper()
	c := &testClock{wall: time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)}
	g, err := NewFile(filepath.Join(t.TempDir(), "activation.json"), "installation-1", "generation-1")
	if err != nil {
		t.Fatal(err)
	}
	g.clock = c
	s := State{Epoch: "installation-1", Generation: "generation-1", Revision: 1, ExpiresAt: c.wall.Add(20 * time.Second)}
	writeState(t, g.path, s)
	return g, c, s
}

func writeState(t *testing.T, path string, s State) {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRequiresCurrentCompleteActivation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*State)
		want   bool
	}{
		{name: "valid", want: true},
		{name: "expired", change: func(s *State) { s.ExpiresAt = s.ExpiresAt.Add(-20 * time.Second) }},
		{name: "revoked", change: func(s *State) { s.Revoked = true }},
		{name: "different epoch", change: func(s *State) { s.Epoch = "replacement" }},
		{name: "different generation", change: func(s *State) { s.Generation = "replacement" }},
		{name: "zero revision", change: func(s *State) { s.Revision = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, s := gateFixture(t)
			if tc.change != nil {
				tc.change(&s)
			}
			writeState(t, g.path, s)
			if err := g.Check(); (err == nil) != tc.want {
				t.Fatalf("Check()=%v, want active=%v", err, tc.want)
			}
		})
	}
}

func TestCheckRejectsMissingMalformedAndNonRegularState(t *testing.T) {
	for _, kind := range []string{"missing", "directory", "fifo", "malformed", "oversized", "missing field", "null", "duplicate", "unknown", "trailing"} {
		t.Run(kind, func(t *testing.T) {
			g, _, s := gateFixture(t)
			raw, _ := json.Marshal(s)
			switch kind {
			case "missing", "directory", "fifo":
				if err := os.Remove(g.path); err != nil {
					t.Fatal(err)
				}
				if kind == "directory" {
					if err := os.Mkdir(g.path, 0700); err != nil {
						t.Fatal(err)
					}
				}
				if kind == "fifo" {
					if err := syscall.Mkfifo(g.path, 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "malformed":
				raw = []byte("secret-payload-is-not-json")
			case "oversized":
				raw = append(raw, []byte(strings.Repeat(" ", 4096))...)
			case "missing field":
				raw = []byte(strings.Replace(string(raw), `"revoked":false,`, "", 1))
			case "null":
				raw = []byte(strings.Replace(string(raw), `"revoked":false`, `"revoked":null`, 1))
			case "duplicate":
				raw = []byte(strings.Replace(string(raw), `"revoked":false`, `"revoked":true,"revoked":false`, 1))
			case "unknown":
				raw = append(raw[:len(raw)-1], []byte(`,"unexpected":true}`)...)
			case "trailing":
				raw = append(raw, []byte(` {}`)...)
			}
			if kind != "missing" && kind != "directory" && kind != "fifo" {
				if err := os.WriteFile(g.path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := g.Check(); err == nil {
				t.Fatal("invalid activation admitted")
			} else if strings.Contains(err.Error(), g.path) || strings.Contains(err.Error(), "secret-payload") {
				t.Fatal("control input leaked in error")
			}
		})
	}
}

func TestObservedRevisionCannotRollBackOrChangeInPlace(t *testing.T) {
	for _, mutation := range []string{"revoked", "generation", "expiry"} {
		t.Run(mutation, func(t *testing.T) {
			g, _, s := gateFixture(t)
			if err := g.Check(); err != nil {
				t.Fatal(err)
			}
			old := s
			if mutation == "revoked" {
				s.Revoked = true
				s.Revision = 2
			}
			if mutation == "generation" {
				s.Generation = "replacement"
				s.Revision = 2
			}
			if mutation == "expiry" {
				s.ExpiresAt = s.ExpiresAt.Add(time.Hour)
			}
			writeState(t, g.path, s)
			if err := g.Check(); err == nil {
				t.Fatal("changed state admitted")
			}
			writeState(t, g.path, old)
			if err := g.Check(); err == nil {
				t.Fatal("prior state resurrected activation")
			}
		})
	}
}

func TestIdenticalStateCannotRenewLeaseAcrossClockRollback(t *testing.T) {
	g, c, s := gateFixture(t)
	if err := g.Check(); err != nil {
		t.Fatal(err)
	}
	c.elapsed = 19 * time.Second
	c.wall = c.wall.Add(-time.Hour)
	writeState(t, g.path, s)
	if err := g.Check(); err != nil {
		t.Fatal("lease expired before monotonic bound")
	}
	c.elapsed = 20 * time.Second
	if err := g.Check(); err == nil {
		t.Fatal("reread or clock rollback extended validity")
	}
}

func TestLocalLeaseIsCappedAndOnlyNewRevisionRenewsIt(t *testing.T) {
	g, c, s := gateFixture(t)
	s.ExpiresAt = c.wall.Add(time.Hour)
	writeState(t, g.path, s)
	if err := g.Check(); err != nil {
		t.Fatal(err)
	}
	c.elapsed = 29 * time.Second
	if err := g.Check(); err != nil {
		t.Fatal(err)
	}
	c.elapsed = 30 * time.Second
	if err := g.Check(); err == nil {
		t.Fatal("local lease exceeded 30 seconds")
	}
	s.Revision++
	writeState(t, g.path, s)
	if err := g.Check(); err != nil {
		t.Fatal("new controller revision did not renew validity")
	}
}

func TestObservedWallExpiryCannotResurrectAfterClockRollback(t *testing.T) {
	g, c, s := gateFixture(t)
	if err := g.Check(); err != nil {
		t.Fatal(err)
	}
	c.wall = s.ExpiresAt
	if err := g.Check(); err == nil {
		t.Fatal("expired wall deadline admitted")
	}
	c.wall = s.ExpiresAt.Add(-time.Hour)
	if err := g.Check(); err == nil {
		t.Fatal("wall rollback resurrected expired revision")
	}
}

func TestConcurrentChecksShareOneObservation(t *testing.T) {
	g, _, _ := gateFixture(t)
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := g.Check(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

func TestNewFileRequiresAbsolutePathAndIdentity(t *testing.T) {
	for _, args := range [][3]string{{"relative", "epoch", "generation"}, {"/control", "", "generation"}, {"/control", "epoch", " "}} {
		if _, err := NewFile(args[0], args[1], args[2]); err == nil {
			t.Fatal("invalid file gate configuration accepted")
		}
	}
}
