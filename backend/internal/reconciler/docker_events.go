// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"bufio"
	"context"
	"io"
	"math/rand/v2"
	"os/exec"
	"strings"
	"time"
)

const dockerEventProjection = `{"project":{{json (index .Actor.Attributes "com.docker.compose.project")}},"type":{{json .Type}},"action":{{json .Action}}}`

func scopedDockerEvent(raw []byte, project string) bool {
	if len(raw) > 65536 {
		return false
	}
	var event struct {
		Project string `json:"project"`
		Type    string `json:"type"`
		Action  string `json:"action"`
	}
	if strictJSON(raw, &event) != nil {
		return false
	}
	if event.Project != project || (event.Type != "container" && event.Type != "network") {
		return false
	}
	if strings.HasPrefix(event.Action, "health_status:") {
		return true
	}
	for _, action := range []string{"create", "start", "stop", "die", "destroy", "restart", "update", "rename", "pause", "unpause", "oom", "kill", "connect", "disconnect"} {
		if action == event.Action {
			return true
		}
	}
	return false
}
func notifyDockerChange(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Watch consumes only projected nonsecret lifecycle metadata. Reconnection
// always schedules a complete resync; a silent stream cannot renew a lease.
// Periodic reconciliation independently verifies all selected instances.
func (d *DockerRuntime) Watch(ctx context.Context, changed chan<- struct{}) {
	retry := 500 * time.Millisecond
	for ctx.Err() == nil {
		streamCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		command := exec.CommandContext(streamCtx, "docker", "events", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--format", dockerEventProjection)
		environment, err := d.commandEnvironment()
		if err != nil {
			cancel()
			return
		}
		command.Env = environment
		command.Stderr = io.Discard
		command.WaitDelay = 100 * time.Millisecond
		output, err := command.StdoutPipe()
		if err == nil {
			err = command.Start()
		}
		if err == nil {
			scanner := bufio.NewScanner(output)
			scanner.Buffer(make([]byte, 4096), 65536)
			for scanner.Scan() {
				if scopedDockerEvent(scanner.Bytes(), d.Setup.Project) {
					notifyDockerChange(changed)
				}
			}
			cancel()
			_ = command.Wait()
		} else {
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		notifyDockerChange(changed)
		timer := time.NewTimer(retry)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if retry < 5*time.Second {
			retry *= 2
			if retry > 5*time.Second {
				retry = 5 * time.Second
			}
		}
	}
}

func waitDockerReconcile(ctx context.Context, changed <-chan struct{}) bool {
	// Jitter avoids synchronous full observations across independent MAS.
	timer := time.NewTimer(time.Duration(float64(5*time.Second) * (0.8 + rand.Float64()*0.4)))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	case <-changed:
		coalesce := time.NewTimer(250 * time.Millisecond)
		defer coalesce.Stop()
		for {
			select {
			case <-ctx.Done():
				return false
			case <-changed:
			case <-coalesce.C:
				return true
			}
		}
	}
}
