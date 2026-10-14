package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func TestEvaluateReceivesActivitySpanOverGRPC(t *testing.T) {
	field := (&cev1.EvaluateRequest{}).ProtoReflect().Descriptor().Fields().ByName("span_id")
	if field == nil || field.Number() != 18 {
		t.Fatal("CE contract must publish span_id at field 18")
	}
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	decisions := newDecisionRegistry()
	client := newTestCognitionEngineClient(t, decisions)
	const traceID = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		spanID string
		block  bool
	}{
		{spanID: "0123456789abcdef"},
		{spanID: "1123456789abcdef", block: true},
	} {
		if tc.block {
			decisions.armBlock(traceID)
		}
		response, err := client.Evaluate(context.Background(), &cev1.EvaluateRequest{
			MasId: "mas-demo", SourceAgentId: "caller", DestinationAgentId: "destination",
			TraceId: traceID, SpanId: tc.spanID,
		})
		if err != nil {
			t.Fatal(err)
		}
		want := cev1.Decision_DECISION_ALLOW
		if tc.block {
			want = cev1.Decision_DECISION_DENY
		}
		if response.Outcome != want || response.TraceId != traceID {
			t.Fatalf("response = %v", response)
		}
		if !strings.Contains(output.String(), "trace_id="+traceID+" span_id="+tc.spanID+" outcome=") {
			t.Fatalf("deserialized activity reference missing from CE log: %s", output.String())
		}
	}
}

func newTestCognitionEngineClient(t *testing.T, decisions *decisionRegistry) cev1.CognitionEngineClient {
	t.Helper()

	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	cev1.RegisterCognitionEngineServer(server, newCognitionEngineServer(decisions))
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

func TestEvaluateDoesNotInventPolicyFromDestinationNames(t *testing.T) {
	client := newTestCognitionEngineClient(t, newDecisionRegistry())

	for _, tc := range []struct {
		name, destination string
	}{
		{name: "financial destination", destination: "financial-advisor"},
		{name: "remediation destination", destination: "remediation"},
		{name: "NOA ingress", destination: "noa-planner"},
		{name: "NOA specialist", destination: "noa-schedule-agent"},
		{name: "NOA MCP", destination: "noa-mcp"},
		{name: "NOA LLM", destination: "noa-llm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := client.Evaluate(context.Background(), &cev1.EvaluateRequest{
				MasId:              "mas-demo",
				SourceAgentId:      "financial-ui",
				DestinationAgentId: tc.destination,
				TraceId:            "0123456789abcdef0123456789abcdef",
				SpanId:             "0123456789abcdef",
			})
			if err != nil {
				t.Fatalf("evaluate: %v", err)
			}
			if response.Outcome != cev1.Decision_DECISION_ALLOW {
				t.Fatalf("outcome = %s, want ALLOW", response.Outcome)
			}
		})
	}
}

func TestArmedTraceIsDeniedOnTheNormalRoute(t *testing.T) {
	decisions := newDecisionRegistry()
	handler := newHandlerWithRegistration(nil, decisions)
	request := httptest.NewRequest(http.MethodPost, "/demo/decisions/block", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		data, _ := io.ReadAll(response.Body)
		t.Fatalf("arm block status = %d: %s", response.Code, data)
	}
	var armed struct {
		Traceparent string `json:"traceparent"`
	}
	if err := json.NewDecoder(response.Body).Decode(&armed); err != nil {
		t.Fatalf("decode armed decision: %v", err)
	}
	parts := strings.Split(armed.Traceparent, "-")
	if len(parts) != 4 {
		t.Fatalf("traceparent = %q", armed.Traceparent)
	}

	client := newTestCognitionEngineClient(t, decisions)
	blocked, err := client.Evaluate(context.Background(), &cev1.EvaluateRequest{
		MasId: "mas-demo", SourceAgentId: "financial-ui", DestinationAgentId: "financial-advisor", TraceId: parts[1], SpanId: parts[2],
	})
	if err != nil {
		t.Fatalf("evaluate armed trace: %v", err)
	}
	if blocked.Outcome != cev1.Decision_DECISION_DENY {
		t.Fatalf("armed outcome = %s, want DENY", blocked.Outcome)
	}

	allowed, err := client.Evaluate(context.Background(), &cev1.EvaluateRequest{
		MasId: "mas-demo", SourceAgentId: "financial-ui", DestinationAgentId: "financial-advisor", TraceId: "1123456789abcdef0123456789abcdef", SpanId: "1123456789abcdef",
	})
	if err != nil {
		t.Fatalf("evaluate ordinary trace: %v", err)
	}
	if allowed.Outcome != cev1.Decision_DECISION_ALLOW {
		t.Fatalf("ordinary outcome = %s, want ALLOW", allowed.Outcome)
	}
}

func TestGetInfoDescribesTheDemoCASAEngine(t *testing.T) {
	response, err := newTestCognitionEngineClient(t, newDecisionRegistry()).GetInfo(context.Background(), &cev1.GetInfoRequest{})
	if err != nil {
		t.Fatalf("get info: %v", err)
	}
	if response.CeType != "CASA" {
		t.Fatalf("CE type = %q, want CASA", response.CeType)
	}
	if response.MatcherStrategy != "demo-fixture-trace-id" {
		t.Fatalf("matcher strategy = %q, want demo-fixture-trace-id", response.MatcherStrategy)
	}
	if len(response.EnabledChecks) != 1 || response.EnabledChecks[0] != "DEMO_FIXTURE_TRACE_ID" {
		t.Fatalf("enabled checks = %v", response.EnabledChecks)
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
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ce_id":"fake-ce-123"}`))
	}))
	defer cfn.Close()

	ceID, err := register(context.Background(), cfn.URL, "demo-fake-ce:18001")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if ceID != "fake-ce-123" {
		t.Fatalf("CE ID = %q, want fake-ce-123", ceID)
	}
	if received["base_url"] != "demo-fake-ce:18001" {
		t.Fatalf("base_url = %v, want demo-fake-ce:18001", received["base_url"])
	}
	if received["endpoint"] != "ioc.ce.v1.CognitionEngine" {
		t.Fatalf("endpoint = %v, want ioc.ce.v1.CognitionEngine", received["endpoint"])
	}
	if received["name"] != "demo-fake-ce" {
		t.Fatalf("name = %v, want demo-fake-ce", received["name"])
	}
	if received["version"] != "demo" {
		t.Fatalf("version = %v, want demo", received["version"])
	}
}

func TestRegisterReusesExistingCEID(t *testing.T) {
	patched := false
	cfn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			patched = r.URL.Path == "/api/cognition-engine/fake-ce-existing"
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"detail":{"error":"already exists","existing_ce_id":"fake-ce-existing"}}`))
	}))
	defer cfn.Close()

	ceID, err := register(context.Background(), cfn.URL, "demo-fake-ce:18001")
	if err != nil {
		t.Fatalf("register existing CE: %v", err)
	}
	if ceID != "fake-ce-existing" {
		t.Fatalf("CE ID = %q, want fake-ce-existing", ceID)
	}
	if !patched {
		t.Fatal("existing registration endpoint was not updated")
	}
}

func TestHeartbeatUsesRegisteredCEID(t *testing.T) {
	var heartbeatPath string
	cfn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Fatalf("method = %q, want PUT", r.Method)
		}
		heartbeatPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer cfn.Close()

	if err := heartbeat(context.Background(), cfn.URL, "fake-ce-123"); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if heartbeatPath != "/api/cognition-engine/fake-ce-123/heartbeat" {
		t.Fatalf("heartbeat path = %q", heartbeatPath)
	}
}
