// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package docker owns bounded native execution and scoped deployment inventory.
package docker

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

type Command struct {
	Args        []string
	Directory   string
	Environment []string
}

func Execute(ctx context.Context, input Command) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	output := dockerCommandOutput{cancel: cancel}
	stderr := dockerCommandOutput{cancel: cancel}
	command := exec.CommandContext(ctx, "docker", input.Args...)
	command.Dir, command.Env = input.Directory, input.Environment
	command.Stdout, command.Stderr = &output, &stderr
	command.WaitDelay = 100 * time.Millisecond
	err := command.Run()
	if output.exceeded || stderr.exceeded {
		return nil, errors.New("Docker process output exceeds limit")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, classifyFailure(stderr.buffer.String())
	}
	return output.buffer.Bytes(), nil
}

// processFailure carries only a fixed diagnosis, never engine output or input.
// Its private type lets callers distinguish trusted diagnostics from arbitrary
// errors returned by injected runners.
type processFailure struct{ diagnostic string }

func (failure *processFailure) Error() string {
	return "Docker process failed: " + failure.diagnostic
}

// FailureDiagnostic returns only an allowlisted diagnosis produced by Execute.
func FailureDiagnostic(err error) string {
	var failure *processFailure
	if errors.As(err, &failure) && failure != nil {
		return failure.diagnostic
	}
	return ""
}

func classifyFailure(stderr string) error {
	message := strings.ToLower(stderr)
	switch {
	case strings.Contains(message, "bind source path does not exist"):
		return &processFailure{"Docker daemon cannot access a bind source; verify the generated file and its visibility to the selected Docker daemon, including Docker Desktop file sharing or remote-host paths"}
	case strings.Contains(message, "network") && strings.Contains(message, "incorrect label") && strings.Contains(message, "com.docker.compose."):
		return &processFailure{"Compose network ownership labels conflict with the selected project; inspect the existing network labels and recover its original owning project before retrying"}
	case strings.Contains(message, "pool overlaps"):
		return &processFailure{"Docker subnet overlaps an existing network; inspect networks on the selected engine and configure a non-overlapping subnet"}
	case strings.Contains(message, "all predefined address pools have been fully subnetted"):
		return &processFailure{"Docker address pools are exhausted; inspect networks on the selected engine and retire only verified unused networks or configure additional address pools"}
	case strings.Contains(message, "port is already allocated"):
		return &processFailure{"a required host port is already allocated; inspect the selected deployment ports and choose an available port or stop its owning service"}
	case strings.Contains(message, "address already in use"):
		return &processFailure{"a required address or port is occupied; inspect the selected deployment ports and the service holding the address"}
	default:
		return errors.New("Docker process failed")
	}
}
