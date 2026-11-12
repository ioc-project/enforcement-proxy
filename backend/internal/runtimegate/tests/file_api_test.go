// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtimegate_test

import (
	"encoding/json"
	"fmt"
	runtimegate "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAtomicRenewalPreservesHeldAdmissionOnCoherentFilesystem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.json")
	state := runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}
	publish := func(value runtimegate.State) error {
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
	gate, err := runtimegate.NewFile(path, state.Epoch, state.Generation)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := runtimegate.Begin(gate)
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

func TestNewFileRequiresAbsolutePathAndIdentity(t *testing.T) {
	for _, args := range [][3]string{{"relative", "epoch", "generation"}, {"/control", "", "generation"}, {"/control", "epoch", " "}} {
		if _, err := runtimegate.NewFile(args[0], args[1], args[2]); err == nil {
			t.Fatal("invalid file gate configuration accepted")
		}
	}
}
