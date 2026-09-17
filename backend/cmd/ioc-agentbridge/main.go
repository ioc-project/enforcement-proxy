//go:build slim

// Command ioc-agentbridge runs the A2A/SLIM enforcement relay.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/agentbridge"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := agentbridge.Run(ctx, os.Getenv); err != nil {
		slog.Error("AgentBridge stopped", "error", err)
		os.Exit(1)
	}
}
