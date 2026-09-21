package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func newTestCognitionEngineClient(t *testing.T) cev1.CognitionEngineClient {
	t.Helper()

	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	cev1.RegisterCognitionEngineServer(server, newCognitionEngineServer())
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		_ = listener.Close()
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	t.Cleanup(cancel)
	connection, err := grpc.DialContext(ctx, "bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		t.Fatalf("dial demo CE: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return cev1.NewCognitionEngineClient(connection)
}

func TestEvaluateMapsDemoDestinationsToAllowAndDeny(t *testing.T) {
	client := newTestCognitionEngineClient(t)

	for _, tc := range []struct {
		name, destination string
		want              cev1.Decision
	}{
		{name: "allows normal destination", destination: "balance-agent", want: cev1.Decision_DECISION_ALLOW},
		{name: "denies beneficiary destination", destination: "beneficiary-agent", want: cev1.Decision_DECISION_DENY},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := client.Evaluate(context.Background(), &cev1.EvaluateRequest{
				MasId:              "mas-demo",
				SourceAgentId:      "financial-ui",
				DestinationAgentId: tc.destination,
				TraceId:            "0123456789abcdef0123456789abcdef",
			})
			if err != nil {
				t.Fatalf("evaluate: %v", err)
			}
			if response.Outcome != tc.want {
				t.Fatalf("outcome = %s, want %s", response.Outcome, tc.want)
			}
		})
	}
}

func TestGetInfoDescribesTheDemoCASAEngine(t *testing.T) {
	response, err := newTestCognitionEngineClient(t).GetInfo(context.Background(), &cev1.GetInfoRequest{})
	if err != nil {
		t.Fatalf("get info: %v", err)
	}
	if response.CeType != "CASA" {
		t.Fatalf("CE type = %q, want CASA", response.CeType)
	}
	if response.MatcherStrategy != "destination-agent-id" {
		t.Fatalf("matcher strategy = %q, want destination-agent-id", response.MatcherStrategy)
	}
}

func TestRegisterPublishesTheGRPCEndpoint(t *testing.T) {
	var received map[string]any
	cfn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/cognition-engine" {
			t.Fatalf("path = %q, want /api/cognition-engine", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatalf("decode registration: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer cfn.Close()

	if err := register(context.Background(), cfn.URL, "demo-fake-ce:18001"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if received["base_url"] != "demo-fake-ce:18001" {
		t.Fatalf("base_url = %v, want demo-fake-ce:18001", received["base_url"])
	}
	if received["endpoint"] != "ioc.ce.v1.CognitionEngine" {
		t.Fatalf("endpoint = %v, want ioc.ce.v1.CognitionEngine", received["endpoint"])
	}
}
