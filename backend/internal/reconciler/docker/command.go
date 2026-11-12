// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package docker owns bounded native execution and scoped deployment inventory.
package docker

import (
	"context"
	"errors"
	"io"
	"os/exec"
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
	command := exec.CommandContext(ctx, "docker", input.Args...)
	command.Dir, command.Env = input.Directory, input.Environment
	command.Stdout, command.Stderr = &output, io.Discard
	command.WaitDelay = 100 * time.Millisecond
	if err := command.Run(); err != nil {
		return nil, errors.New("Docker process failed")
	}
	if output.exceeded {
		return nil, errors.New("Docker process output exceeds limit")
	}
	return output.buffer.Bytes(), nil
}
