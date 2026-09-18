//go:build slim

// Package agentbridge exposes the reusable AgentBridge runtime entry point.
package agentbridge

import (
	"context"

	slimruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge/slim"
)

// Run loads configuration and serves the relay until cancellation or a runtime error.
func Run(ctx context.Context, getenv func(string) string) error {
	return slimruntime.Run(ctx, getenv)
}
