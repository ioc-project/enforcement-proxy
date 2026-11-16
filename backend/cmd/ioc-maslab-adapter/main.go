// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/logging"
)

func main() {
	logger, err := logging.FromEnv(os.Stderr, os.Getenv)
	if err != nil {
		slog.Error("logging configuration", "error", err)
		os.Exit(1)
	}
	slog.SetDefault(logger)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := maslab.Run(ctx, os.Getenv); err != nil {
		slog.Error("MasLab adapter stopped", "error", err)
		os.Exit(1)
	}
}
