// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	shadiverifier "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/ingress"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/telemetry"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/logging"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--telemetry-healthcheck" {
		if telemetry.CheckHealth() != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--provider-healthcheck" {
		if provider.CheckHealth() != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--healthcheck" {
		if err := shadiverifier.CheckHealth(os.Getenv); err != nil {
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
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	run := shadiverifier.Run
	if len(os.Args) == 2 && os.Args[1] == "--ingress" {
		run = ingress.Run
	}
	if len(os.Args) == 2 && os.Args[1] == "--provider" {
		run = provider.Run
	}
	if len(os.Args) == 2 && os.Args[1] == "--telemetry" {
		run = telemetry.Run
	}
	if err := run(ctx, os.Getenv); err != nil {
		slog.Error("SHADi sender verifier stopped", "error", err)
		os.Exit(1)
	}
}
