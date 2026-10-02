// Command ioc-shadi-hooks serves the hosted authorization adapter, not an agent runtime.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/shadihooks"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := shadihooks.Run(ctx, os.Getenv); err != nil {
		slog.Error("SHADi hook adapter stopped", "error", err)
		os.Exit(1)
	}
}
