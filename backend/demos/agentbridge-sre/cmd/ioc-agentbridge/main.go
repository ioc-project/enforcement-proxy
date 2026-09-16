//go:build demo

// Command ioc-agentbridge terminates an inbound SLIMRPC A2A session, requests
// a CF disposition, and creates a distinct outbound session only when allowed.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	a2aslimrpc "github.com/agntcy/slim-a2a-go/a2aslimrpc/v1"
	slim "github.com/agntcy/slim-bindings-go"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/demos/agentbridge-sre/internal/agentbridge"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/sidecar"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type journalMetrics struct{}

func (journalMetrics) Dropped(int64)    {}
func (journalMetrics) DeliveryFailure() {}
func (journalMetrics) QueueDepth(int64) {}

type slimSender struct{ transport *a2aslimrpc.Transport }

func (s slimSender) SendMessage(ctx context.Context, request *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	return s.transport.SendMessage(ctx, nil, request)
}

func main() {
	runtime, err := sidecar.RuntimeConfigFromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	masID, err := readRequiredFile(env("MAS_ID_FILE", "/demo-state/mas-id"))
	if err != nil {
		log.Fatal(err)
	}
	journal, err := sidecar.DialAuditJournal(context.Background(), runtime.AuditJournalAddress, runtime.AuditJournalQueueCapacity, runtime.AuditJournalRPCTimeout, journalMetrics{}, runtime.AuditJournalTLS, runtime.AuditJournalAllowInsecureLocal)
	if err != nil {
		log.Fatal(err)
	}
	defer journal.Close()
	client := cf.NewRetryingClient(runtime.CF)
	defer client.Close()
	if err := serve(runtime, masID, client, journal); err != nil {
		log.Fatal(err)
	}
}

func serve(runtime sidecar.RuntimeConfig, masID string, client cf.Client, journal mediation.Store) error {
	slim.InitializeWithDefaults()
	service := slim.GetGlobalService()
	bridgeName, err := slim.NameFromString(env("SLIM_BRIDGE", "acme/prod/ioc-enforcement-proxy"))
	if err != nil {
		return fmt.Errorf("AgentBridge name: %w", err)
	}
	app, err := service.CreateAppWithSecret(bridgeName, env("SLIM_SHARED_SECRET", "secretsecretsecretsecretsecretsecret"))
	if err != nil {
		return fmt.Errorf("create SLIM app: %w", err)
	}
	connection, err := service.Connect(slim.NewInsecureClientConfig(env("SLIM_URL", "http://demo-slim-node:46357")))
	if err != nil {
		return fmt.Errorf("connect SLIM: %w", err)
	}
	if err := app.Subscribe(bridgeName, &connection); err != nil {
		return fmt.Errorf("subscribe bridge: %w", err)
	}
	slimDestination, policyDestination := configuredDestinations(os.Getenv)
	remoteName, err := slim.NameFromString(slimDestination)
	if err != nil {
		return fmt.Errorf("destination name: %w", err)
	}
	channel := slim.ChannelNewWithConnection(app, remoteName, &connection)
	defer channel.Destroy()
	transport := a2aslimrpc.NewTransport(channel)
	defer transport.Destroy() //nolint:errcheck
	executor := &agentbridge.Executor{
		Relay:    agentbridge.Relay{Mediation: mediation.Service{CF: client, Store: journal, Capture: runtime.Capture, FailurePosture: runtime.FailurePosture}},
		Sender:   slimSender{transport: transport},
		Metadata: mediation.Metadata{MASID: masID, SourceAgentID: env("SLIM_SOURCE", "acme/prod/triage"), DestinationAgentID: policyDestination, Protocol: "a2a", Route: "SendMessage", ItemKind: "a2a.message", OperatingModel: "agentbridge", Transport: cf.TransportSLIM, Extra: map[string]string{cf.KeySLIMSource: env("SLIM_SOURCE", "acme/prod/triage"), cf.KeySLIMDestination: slimDestination}},
	}
	server := slim.ServerNewWithConnection(app, bridgeName, &connection)
	a2aslimrpc.NewHandler(a2asrv.NewHandler(executor)).RegisterWith(server)
	log.Printf("AgentBridge ready as %s; forwarding to %s", bridgeName.String(), remoteName.String())
	return server.Serve()
}

func configuredDestinations(getenv func(string) string) (string, string) {
	slimDestination := strings.TrimSpace(getenv("SLIM_DESTINATION"))
	if slimDestination == "" {
		slimDestination = "acme/prod/remediation"
	}
	policyDestination := strings.TrimSpace(getenv("CF_DESTINATION"))
	if policyDestination == "" {
		policyDestination = slimDestination
	}
	return slimDestination, policyDestination
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func readRequiredFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read MAS id: %w", err)
	}
	if value := strings.TrimSpace(string(data)); value != "" {
		return value, nil
	}
	return "", fmt.Errorf("MAS id is empty")
}

var _ a2aclient.Transport = (*a2aslimrpc.Transport)(nil)
