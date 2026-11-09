// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/logging"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/openshellmiddleware"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--healthcheck" {
		if openshellmiddleware.CheckHealth(os.Getenv) != nil {
			os.Exit(1)
		}
		return
	}
	logger, err := logging.FromEnv(os.Stderr, os.Getenv)
	if err != nil {
		slog.Error("logging configuration", "error", err)
		os.Exit(1)
	}
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := openshellmiddleware.Run(ctx, os.Getenv); err != nil {
		slog.Error("OpenShell middleware stopped", "error", err)
		os.Exit(1)
	}
}
