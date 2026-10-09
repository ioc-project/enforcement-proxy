package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/shadiverifier"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := shadiverifier.Run(ctx, os.Getenv); err != nil {
		slog.Error("SHADi sender verifier stopped", "error", err)
		os.Exit(1)
	}
}
