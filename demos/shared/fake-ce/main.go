// demo-fake-ce is a deterministic Cognition Engine substitute for local demos.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"google.golang.org/grpc"
)

type cognitionEngineServer struct {
	cev1.UnimplementedCognitionEngineServer
}

func newCognitionEngineServer() *cognitionEngineServer {
	return &cognitionEngineServer{}
}

func (s *cognitionEngineServer) Evaluate(_ context.Context, request *cev1.EvaluateRequest) (*cev1.EvaluateResponse, error) {
	if request.DestinationAgentId == "beneficiary-agent" {
		return &cev1.EvaluateResponse{
			Outcome:      cev1.Decision_DECISION_DENY,
			DenialReason: cev1.DenialReason_DENIAL_REASON_DEVIATES_FROM_INTENT,
			Reason:       "blocked by deterministic demo policy",
			ChecksRun: []*cev1.CheckResult{{
				CheckId: "DESTINATION_AGENT_ID",
				Passed:  false,
				Reason:  "beneficiary-agent is blocked in this demo",
			}},
			ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC,
			TraceId:            request.TraceId,
		}, nil
	}

	return &cev1.EvaluateResponse{
		Outcome: cev1.Decision_DECISION_ALLOW,
		ChecksRun: []*cev1.CheckResult{{
			CheckId: "DESTINATION_AGENT_ID",
			Passed:  true,
			Reason:  "destination is allowed by deterministic demo policy",
		}},
		ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC,
		TraceId:            request.TraceId,
	}, nil
}

func (s *cognitionEngineServer) GetInfo(context.Context, *cev1.GetInfoRequest) (*cev1.GetInfoResponse, error) {
	return &cev1.GetInfoResponse{
		CeType:          "CASA",
		Version:         "demo",
		EnabledChecks:   []string{"DESTINATION_AGENT_ID"},
		MatcherStrategy: "destination-agent-id",
	}, nil
}

func newHandler() http.Handler {
	return newHandlerWithRegistration(nil)
}

func newHandlerWithRegistration(registered *atomic.Bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /registration", func(w http.ResponseWriter, _ *http.Request) {
		if registered == nil || registered.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "registration pending", http.StatusServiceUnavailable)
	})
	return mux
}

func register(ctx context.Context, cfnURL, grpcAddress string) error {
	body, _ := json.Marshal(map[string]any{"ce_type": "CASA", "base_url": grpcAddress, "endpoint": "ioc.ce.v1.CognitionEngine", "mas_auto_associate": true})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfnURL, "/")+"/api/cognition-engine", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("CFN registration returned %d: %s", response.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

func main() {
	cfnURL, grpcAddress := os.Getenv("CFN_URL"), os.Getenv("ADVERTISED_GRPC_ADDRESS")
	if cfnURL == "" {
		cfnURL = "http://ioc-scale-cfn-svc:9002"
	}
	if grpcAddress == "" {
		grpcAddress = "demo-fake-ce:18001"
	}
	grpcListenAddress := os.Getenv("GRPC_LISTEN_ADDRESS")
	if grpcListenAddress == "" {
		grpcListenAddress = ":18001"
	}
	listener, err := net.Listen("tcp", grpcListenAddress)
	if err != nil {
		log.Fatalf("listen for Fake CE gRPC: %v", err)
	}
	grpcServer := grpc.NewServer()
	cev1.RegisterCognitionEngineServer(grpcServer, newCognitionEngineServer())
	go func() {
		log.Printf("Fake CE gRPC listening on %s", grpcListenAddress)
		if err := grpcServer.Serve(listener); err != nil {
			log.Printf("Fake CE gRPC stopped: %v", err)
		}
	}()

	var registered atomic.Bool
	go func() {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := register(ctx, cfnURL, grpcAddress)
			cancel()
			if err == nil {
				registered.Store(true)
				log.Printf("registered Fake CE at %s", grpcAddress)
				return
			}
			log.Printf("Fake CE registration pending: %v", err)
			time.Sleep(2 * time.Second)
		}
	}()
	log.Fatal(http.ListenAndServe(":18000", newHandlerWithRegistration(&registered)))
}
