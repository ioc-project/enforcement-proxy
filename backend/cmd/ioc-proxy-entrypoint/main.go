// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-proxy-entrypoint/internal/entrypoint"
)

func main() {
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot resolve proxy entrypoint")
		os.Exit(1)
	}
	if cooperativeMode(executable, os.Args[1:]) {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		err := runCooperative(ctx, os.Args[2:])
		stopped := ctx.Err() != nil
		stop()
		if err != nil && !stopped {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	path, args := entrypoint.Resolve(os.Args[1:])
	if err := syscall.Exec(path, args, os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "qualified proxy entrypoint unavailable")
		os.Exit(1)
	}
}
