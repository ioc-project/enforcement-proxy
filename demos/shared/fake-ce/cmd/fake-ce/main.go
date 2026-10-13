// demo-fake-ce is a deterministic Cognition Engine substitute for local demos.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type oxpRetryPolicy struct {
	attempts int
	interval time.Duration
}

func defaultOXPRetryPolicy() oxpRetryPolicy {
	return oxpRetryPolicy{attempts: 3, interval: 25 * time.Millisecond}
}

func oxpRetryPolicyFromEnv() (oxpRetryPolicy, error) {
	policy := defaultOXPRetryPolicy()
	if raw := os.Getenv("OXP_CONTEXT_RETRY_ATTEMPTS"); raw != "" {
		attempts, err := strconv.Atoi(raw)
		if err != nil || attempts < 1 || attempts > 10 {
			return oxpRetryPolicy{}, fmt.Errorf("OXP_CONTEXT_RETRY_ATTEMPTS must be between 1 and 10")
		}
		policy.attempts = attempts
	}
	if raw := os.Getenv("OXP_CONTEXT_RETRY_INTERVAL"); raw != "" {
		interval, err := time.ParseDuration(raw)
		if err != nil || interval <= 0 || interval > time.Second {
			return oxpRetryPolicy{}, fmt.Errorf("OXP_CONTEXT_RETRY_INTERVAL must be between 0 and 1s")
		}
		policy.interval = interval
	}
	return policy, nil
}

type cognitionEngineServer struct {
	cev1.UnimplementedCognitionEngineServer
	decisions *decisionRegistry
	oxp       *oxp.Client
	oxpretry  oxpRetryPolicy
	policy    contentPolicy
	native    *nativeResolver
	// Explicit first-phase profile: only this destination requires OXP content.
	// Other routes retain the existing trace-armed integration fixture.
	contentDestination string
}

type decisionRegistry struct {
	mu      sync.Mutex
	blocked map[string]time.Time
}

func newDecisionRegistry() *decisionRegistry {
	return &decisionRegistry{blocked: make(map[string]time.Time)}
}

func (r *decisionRegistry) armBlock(traceID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.blocked[traceID] = time.Now().Add(5 * time.Minute)
}

func (r *decisionRegistry) isBlocked(traceID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	expires, ok := r.blocked[traceID]
	if !ok {
		return false
	}
	if time.Now().After(expires) {
		delete(r.blocked, traceID)
		return false
	}
	return true
}

func newCognitionEngineServer(decisions *decisionRegistry) *cognitionEngineServer {
	return &cognitionEngineServer{decisions: decisions, oxpretry: defaultOXPRetryPolicy()}
}

func (s *cognitionEngineServer) Evaluate(ctx context.Context, request *cev1.EvaluateRequest) (*cev1.EvaluateResponse, error) {
	if s.native != nil {
		if !validEventID(request.TraceId, 32) || !validEventID(request.SpanId, 16) || request.SourceAgentId == "" || request.DestinationAgentId == "" {
			return nil, status.Error(codes.InvalidArgument, "native enforcement requires a valid activity reference and identities")
		}
		mas, err := s.native.masID()
		if err != nil || request.MasId != mas {
			return nil, status.Error(codes.FailedPrecondition, "native MAS identity unavailable or mismatched")
		}
		if _, selected := s.native.selectScope(request.DestinationAgentId); selected {
			return s.evaluateNative(ctx, request)
		}
		for _, rule := range s.policy.DenyRules {
			for _, destination := range rule.Destinations {
				if destination == request.DestinationAgentId {
					return nil, status.Error(codes.FailedPrecondition, "content policy destination lacks a native resolver mapping")
				}
			}
			if len(rule.Destinations) == 0 {
				return nil, status.Error(codes.FailedPrecondition, "global content policy requires a native resolver mapping")
			}
		}
		log.Printf("flow component=fake-ce event=native_policy_scope trace_id=%s span_id=%s outcome=ALLOW content_evaluated=false reason=no_active_destination_rule", request.TraceId, request.SpanId)
		return &cev1.EvaluateResponse{TraceId: request.TraceId, Outcome: cev1.Decision_DECISION_ALLOW, ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC, Reason: "no content restriction is configured for this destination", ChecksRun: []*cev1.CheckResult{{CheckId: "NO_ACTIVE_CONTENT_RULE", Passed: true, Reason: "destination outside configured content policies"}}}, nil
	}
	if s.oxp != nil && (s.contentDestination == "" || request.DestinationAgentId == s.contentDestination) {
		return s.evaluateOXP(ctx, request)
	}
	if s.decisions.isBlocked(request.TraceId) {
		log.Printf("flow component=fake-ce event=evaluate trace_id=%s span_id=%s outcome=DENY fixture=true", request.TraceId, request.SpanId)
		return &cev1.EvaluateResponse{
			Outcome:      cev1.Decision_DECISION_DENY,
			DenialReason: cev1.DenialReason_DENIAL_REASON_DEVIATES_FROM_INTENT,
			Reason:       "blocked by deterministic demo policy",
			ChecksRun: []*cev1.CheckResult{{
				CheckId: "DEMO_FIXTURE_TRACE_ID",
				Passed:  false,
				Reason:  "this trace was armed for the deterministic block scenario",
			}},
			ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC,
			TraceId:            request.TraceId,
		}, nil
	}

	log.Printf("flow component=fake-ce event=evaluate trace_id=%s span_id=%s outcome=ALLOW fixture=true", request.TraceId, request.SpanId)
	return &cev1.EvaluateResponse{
		Outcome: cev1.Decision_DECISION_ALLOW,
		ChecksRun: []*cev1.CheckResult{{
			CheckId: "DEMO_FIXTURE_TRACE_ID",
			Passed:  true,
			Reason:  "this trace was not armed for the deterministic block scenario",
		}},
		ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC,
		TraceId:            request.TraceId,
	}, nil
}

func (s *cognitionEngineServer) GetInfo(context.Context, *cev1.GetInfoRequest) (*cev1.GetInfoResponse, error) {
	if s.native != nil {
		return &cev1.GetInfoResponse{CeType: "CASA", Version: "demo-native-oxp", EnabledChecks: []string{"NATIVE_OXP_CONTENT", "DEMO_CONTENT_POLICY"}, MatcherStrategy: "native-a2a-exact-send-parent"}, nil
	}
	if s.oxp != nil {
		return &cev1.GetInfoResponse{CeType: "CASA", Version: "demo-oxp", EnabledChecks: []string{"DEMO_OXP_ACTIVITY", "DEMO_CONTENT_POLICY"}, MatcherStrategy: "demo-oxp-proposed-activity"}, nil
	}
	return &cev1.GetInfoResponse{
		CeType:          "CASA",
		Version:         "demo",
		EnabledChecks:   []string{"DEMO_FIXTURE_TRACE_ID"},
		MatcherStrategy: "demo-fixture-trace-id",
	}, nil
}

func newHandler() http.Handler {
	return newHandlerWithRegistration(nil, newDecisionRegistry())
}

func newHandlerWithRegistration(registered *atomic.Bool, decisions *decisionRegistry, sharedEvents ...*eventInbox) http.Handler {
	mux := http.NewServeMux()
	events := newEventInbox()
	if len(sharedEvents) > 0 {
		events = sharedEvents[0]
	}
	mux.Handle("POST /demo/events", events)
	mux.Handle("GET /demo/events", events)
	mux.HandleFunc("POST /demo/events/correlate", events.correlate)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /registration", func(w http.ResponseWriter, _ *http.Request) {
		if registered == nil || registered.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, "registration pending", http.StatusServiceUnavailable)
	})
	if os.Getenv("DEMO_CE_PROFILE") != "native" {
		mux.HandleFunc("POST /demo/decisions/block", func(w http.ResponseWriter, _ *http.Request) {
			traceIDBytes, spanIDBytes := make([]byte, 16), make([]byte, 8)
			if _, err := rand.Read(traceIDBytes); err != nil {
				http.Error(w, "generate trace ID", http.StatusInternalServerError)
				return
			}
			if _, err := rand.Read(spanIDBytes); err != nil {
				http.Error(w, "generate span ID", http.StatusInternalServerError)
				return
			}
			traceID := hex.EncodeToString(traceIDBytes)
			decisions.armBlock(traceID)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"traceparent": "00-" + traceID + "-" + hex.EncodeToString(spanIDBytes) + "-01",
			})
		})
	}
	return mux
}

func register(ctx context.Context, cfnURL, grpcAddress string) (string, error) {
	body, _ := json.Marshal(map[string]any{"name": "demo-fake-ce", "version": "demo", "ce_type": "CASA", "base_url": grpcAddress, "endpoint": "ioc.ce.v1.CognitionEngine", "mas_auto_associate": true})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfnURL, "/")+"/api/cognition-engine", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusConflict {
		var conflict struct {
			Detail struct {
				ExistingCEID string `json:"existing_ce_id"`
			} `json:"detail"`
		}
		if err := json.NewDecoder(response.Body).Decode(&conflict); err != nil {
			return "", fmt.Errorf("decode existing CFN registration: %w", err)
		}
		if conflict.Detail.ExistingCEID == "" {
			return "", fmt.Errorf("CFN registration conflict returned no existing_ce_id")
		}
		return conflict.Detail.ExistingCEID, nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return "", fmt.Errorf("CFN registration returned %d: %s", response.StatusCode, strings.TrimSpace(string(data)))
	}
	var registered struct {
		CEID string `json:"ce_id"`
	}
	if err := json.NewDecoder(response.Body).Decode(&registered); err != nil {
		return "", fmt.Errorf("decode CFN registration: %w", err)
	}
	if registered.CEID == "" {
		return "", fmt.Errorf("CFN registration returned no ce_id")
	}
	return registered.CEID, nil
}

func heartbeat(ctx context.Context, cfnURL, ceID string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(cfnURL, "/")+"/api/cognition-engine/"+ceID+"/heartbeat", nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("CFN heartbeat returned %d: %s", response.StatusCode, strings.TrimSpace(string(data)))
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
	decisions := newDecisionRegistry()
	grpcServer := grpc.NewServer()
	engine := newCognitionEngineServer(decisions)
	events := newEventInbox()
	if api := os.Getenv("DEMO_CE_NATIVE_OXP_URL"); api != "" {
		var scopes []nativeScope
		raw := []byte(os.Getenv("DEMO_CE_NATIVE_SCOPE"))
		if json.Unmarshal(raw, &scopes) != nil {
			var scope nativeScope
			if json.Unmarshal(raw, &scope) != nil {
				log.Fatal("invalid native scope mapping")
			}
			scopes = []nativeScope{scope}
		}
		if len(scopes) == 0 {
			log.Fatal("native resolver requires scope mappings")
		}
		seen := map[string]bool{}
		for _, scope := range scopes {
			if (scope.MAS == "" && os.Getenv("DEMO_CE_NATIVE_MAS_FILE") == "") || scope.Source == "" || scope.Destination == "" || scope.Service == "" || scope.SourceName == "" || scope.TargetName == "" || scope.Tool == "" || seen[scope.Destination] {
				log.Fatal("incomplete or duplicate native scope")
			}
			seen[scope.Destination] = true
		}
		if os.Getenv("OXP_API_URL") != "" {
			log.Fatal("native and demo OXP resolvers require separate profiles")
		}
		policy, err := loadContentPolicy(os.Getenv("DEMO_CE_POLICY_FILE"))
		if err != nil {
			log.Fatal("invalid native content policy")
		}
		retry, err := oxpRetryPolicyFromEnv()
		if err != nil {
			log.Fatal("invalid native retry policy")
		}
		engine.native = &nativeResolver{inbox: events, api: api, scope: scopes[0], scopes: scopes, masFile: os.Getenv("DEMO_CE_NATIVE_MAS_FILE")}
		engine.policy, engine.oxpretry = policy, retry
	}
	if os.Getenv("DEMO_CE_PROFILE") == "native" && engine.native == nil {
		log.Fatal("native profile requires native OXP configuration; trace fixture fallback is disabled")
	}
	engine.contentDestination = os.Getenv("DEMO_CE_CONTENT_DESTINATION")
	if engine.contentDestination != "" && os.Getenv("OXP_API_URL") == "" {
		log.Fatal("content destination requires OXP_API_URL")
	}
	if apiURL := os.Getenv("OXP_API_URL"); apiURL != "" {
		policy, err := loadContentPolicy(os.Getenv("DEMO_CE_POLICY_FILE"))
		if err != nil {
			log.Fatalf("invalid Fake CE demo policy: %v", err)
		}
		engine.policy = policy
		retryPolicy, err := oxpRetryPolicyFromEnv()
		if err != nil {
			log.Fatalf("invalid Fake CE OXP retry configuration: %v", err)
		}
		engine.oxp = &oxp.Client{APIURL: apiURL}
		engine.oxpretry = retryPolicy
	}
	cev1.RegisterCognitionEngineServer(grpcServer, engine)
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
			ceID, err := register(ctx, cfnURL, grpcAddress)
			cancel()
			if err == nil {
				ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
				err = heartbeat(ctx, cfnURL, ceID)
				cancel()
			}
			if err == nil {
				registered.Store(true)
				log.Printf("registered Fake CE at %s with ce_id=%s", grpcAddress, ceID)
				// The demo management plane marks CEs offline after three seconds.
				for range time.Tick(time.Second) {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					err := heartbeat(ctx, cfnURL, ceID)
					cancel()
					if err != nil {
						log.Printf("Fake CE heartbeat failed: %v", err)
					}
				}
			}
			log.Printf("Fake CE registration or heartbeat pending: %v", err)
			time.Sleep(2 * time.Second)
		}
	}()
	log.Fatal(http.ListenAndServe(":18000", newHandlerWithRegistration(&registered, decisions, events)))
}
