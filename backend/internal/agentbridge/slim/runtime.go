//go:build slim

// Package slim runs A2A/SLIMRPC and native MCP/SLIM relays with CF mediation.
package slim

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	a2aslimrpc "github.com/agntcy/slim-a2a-go/a2aslimrpc/v1"
	slim "github.com/agntcy/slim-bindings-go"
	"github.com/agntcy/slim-bindings-go/slimrpc"

	adapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	a2aadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge/a2a"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditjournal"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type slimSender struct{ transport *a2aslimrpc.Transport }

func (s slimSender) SendMessage(ctx context.Context, r *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	return s.transport.SendMessage(ctx, nil, r)
}

// Run loads configuration and serves the relay until cancellation or a runtime error.
func Run(ctx context.Context, getenv func(string) string) error {
	config, err := adapter.ConfigFromEnv(getenv)
	if err != nil {
		return err
	}
	sourceSecret, err := readSecret(config.SourceSecretFile)
	if err != nil {
		return err
	}
	destinationSecret, err := readSecret(config.DestinationSecretFile)
	if err != nil {
		return err
	}
	if sourceSecret == destinationSecret {
		return fmt.Errorf("source and destination secrets must differ")
	}
	metrics := &journalMetrics{}
	address := strings.TrimSpace(getenv("AGENTBRIDGE_METRICS_ADDRESS"))
	if address == "" {
		address = "127.0.0.1:9090"
	}
	return withMetrics(ctx, address, metrics, func(ctx context.Context) error {
		runtime := config.Runtime
		journal, err := auditjournal.DialAuditJournal(ctx, runtime.AuditJournalAddress, runtime.AuditJournalQueueCapacity, runtime.AuditJournalRPCTimeout, metrics, runtime.AuditJournalTLS, runtime.AuditJournalAllowInsecureLocal)
		if err != nil {
			return err
		}
		defer journal.Close()
		client := cf.NewRetryingClient(runtime.CF)
		defer client.Close()
		core := mediation.Service{CF: client, Store: journal, Capture: runtime.Capture, FailurePosture: runtime.FailurePosture}
		return serve(ctx, config, sourceSecret, destinationSecret, core)
	})
}

func readSecret(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read SLIM shared secret: %w", err)
	}
	secret := strings.TrimSpace(string(data))
	if len(secret) < 32 {
		return "", fmt.Errorf("SLIM shared secret must contain at least 32 bytes")
	}
	return secret, nil
}

func connectionConfig(endpoint string, allowPlaintext bool) slim.ClientConfig {
	if allowPlaintext && strings.HasPrefix(endpoint, "http://") {
		return slim.NewInsecureClientConfig(endpoint)
	}
	return slim.NewSecureClientConfig(endpoint)
}

func serve(ctx context.Context, config adapter.Config, sourceSecret, destinationSecret string, core mediation.Service) error {
	slim.InitializeWithDefaults()
	service := slim.GetGlobalService()
	defer service.Destroy()
	defer service.Shutdown()
	bridge, err := slim.NameFromString(config.Route.Bridge)
	if err != nil {
		return fmt.Errorf("bridge name: %w", err)
	}
	defer bridge.Destroy()
	destination, err := slim.NameFromString(config.Route.Destination)
	if err != nil {
		return fmt.Errorf("destination name: %w", err)
	}
	defer destination.Destroy()
	app, err := service.CreateAppWithSecret(bridge, sourceSecret)
	if err != nil {
		return fmt.Errorf("create SLIM app: %w", err)
	}
	defer app.Destroy()
	ingressConnection, err := service.Connect(connectionConfig(config.IngressEndpoint, config.AllowPlaintext))
	if err != nil {
		return fmt.Errorf("connect ingress SLIM: %w", err)
	}
	defer service.Disconnect(ingressConnection)
	if err := app.Subscribe(bridge, &ingressConnection); err != nil {
		return fmt.Errorf("subscribe ingress bridge: %w", err)
	}
	defer app.Unsubscribe(bridge, &ingressConnection)
	egressName, err := slim.NameFromString(config.Route.Bridge + "-egress")
	if err != nil {
		return err
	}
	defer egressName.Destroy()
	egress, err := service.CreateAppWithSecret(egressName, destinationSecret)
	if err != nil {
		return err
	}
	defer egress.Destroy()
	egressConnection, err := service.Connect(connectionConfig(config.EgressEndpoint, config.AllowPlaintext))
	if err != nil {
		return fmt.Errorf("connect egress SLIM: %w", err)
	}
	defer service.Disconnect(egressConnection)
	if err := egress.Subscribe(egressName, &egressConnection); err != nil {
		return fmt.Errorf("subscribe egress bridge: %w", err)
	}
	defer egress.Unsubscribe(egressName, &egressConnection)
	if config.Protocol == "mcp" {
		if err := egress.SetRoute(destination, egressConnection); err != nil {
			return fmt.Errorf("MCP egress route: %w", err)
		}
		slog.Info("AgentBridge starting MCP tools-only profile", "bridge", config.Route.Bridge, "destination", config.Route.Destination, "require_mls", config.RequireMLS)
		return newMCPServer(app, egress, destination, config, core).serve(ctx)
	}
	channel := slim.ChannelNewWithConnection(egress, destination, &egressConnection)
	transport := a2aslimrpc.NewTransport(channel)
	defer transport.Destroy() // Transport owns and destroys the channel.
	executor := &a2aadapter.Executor{Mediation: core, Sender: slimSender{transport: transport}, Route: config.Route, SessionID: slimrpc.SessionIdFromContext, Correlate: correlate, MaxBodyBytes: config.Runtime.MaxMediatedBodyBytes, Timeout: config.RequestTimeout}
	if err := executor.Validate(); err != nil {
		return err
	}
	handler := a2aslimrpc.NewHandler(a2aadapter.NewHandler(executor))
	if !config.RequireMLS {
		// Legacy local demo clients create channels that the native session listener
		// cannot observe. This server path deliberately has no physical-source
		// assertion, so it is available only through the explicit local switch.
		slog.Warn("AgentBridge starting local compatibility mode without MLS or native source authentication")
		server := slim.ServerNewWithConnection(app, bridge, &ingressConnection)
		defer server.Destroy()
		handler.RegisterWith(server)
		done := make(chan error, 1)
		go func() { done <- server.Serve() }()
		select {
		case err := <-done:
			server.Shutdown()
			return err
		case <-ctx.Done():
			// Native SLIM 1.4.0 can lose Shutdown before Serve installs its
			// drain signal. Retry until Serve exits, including canceled startup.
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			for {
				server.Shutdown()
				select {
				case err := <-done:
					// Join before destroying the server, app or transport.
					return err
				case <-ticker.C:
				}
			}
		}
	}
	server := &authenticatedServer{app: app, source: config.Route.Source, handler: handler, timeout: config.RequestTimeout, maxBytes: config.Runtime.MaxMediatedBodyBytes, requireMLS: true}
	slog.Info("AgentBridge starting", "bridge", config.Route.Bridge, "destination", config.Route.Destination, "source_binding", "authenticated_route")
	return server.serve(ctx)
}
