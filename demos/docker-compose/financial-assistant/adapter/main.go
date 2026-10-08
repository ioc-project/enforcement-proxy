// Command financial-a2a-adapter retains the UI's HTTP A2A/task endpoint. It
// publishes the proposal before asking its private trusted SHADi host to send.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	hostipc "github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

type sender interface {
	SendMessage(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error)
}

type forwarder struct {
	sender        sender
	fixtureURL    string
	fixtureClient *http.Client
	component     string
}

func traceIDFromTraceparent(traceparent string) string {
	parts := strings.Split(strings.TrimSpace(traceparent), "-")
	if len(parts) != 4 || len(parts[1]) != 32 || len(parts[2]) != 16 {
		return "unknown"
	}
	if _, err := hex.DecodeString(parts[1] + parts[2]); err != nil {
		return "unknown"
	}
	return parts[1]
}

func newTraceparent() (string, error) {
	traceID := make([]byte, 16)
	spanID := make([]byte, 8)
	if _, err := rand.Read(traceID); err != nil {
		return "", err
	}
	if _, err := rand.Read(spanID); err != nil {
		return "", err
	}
	return "00-" + hex.EncodeToString(traceID) + "-" + hex.EncodeToString(spanID) + "-01", nil
}

func spanIDFromTraceparent(traceparent string) string {
	if traceIDFromTraceparent(traceparent) == "unknown" {
		return "unknown"
	}
	return strings.Split(strings.TrimSpace(traceparent), "-")[2]
}

func ensureTraceparent(ctx context.Context) (context.Context, error) {
	metadata, _ := hostipc.MetadataFromContext(ctx)
	if traceIDFromTraceparent(metadata["traceparent"]) != "unknown" {
		return ctx, nil
	}
	traceparent, err := newTraceparent()
	if err != nil {
		return nil, err
	}
	return hostipc.WithMetadata(ctx, map[string]string{"traceparent": traceparent}), nil
}

func logFlow(component, event string, ctx context.Context, fields ...string) {
	if component == "" {
		component = "financial-adapter"
	}
	metadata, _ := hostipc.MetadataFromContext(ctx)
	message := fmt.Sprintf("flow component=%s event=%s trace_id=%s span_id=%s", component, event, traceIDFromTraceparent(metadata["traceparent"]), spanIDFromTraceparent(metadata["traceparent"]))
	for index := 0; index+1 < len(fields); index += 2 {
		message += fmt.Sprintf(" %s=%s", fields[index], fields[index+1])
	}
	log.Print(message)
}

func (f forwarder) flowComponent() string {
	if f.component != "" {
		return f.component
	}
	return "financial-adapter"
}

func incomingTraceparent(ctx context.Context, exec *a2asrv.ExecutorContext) string {
	if exec != nil {
		if exec.Message != nil {
			if observe, ok := exec.Message.Metadata["observe"].(map[string]any); ok {
				if carrier, ok := observe["traceparent"].(string); ok && carrier != "" {
					return carrier
				}
			}
		}
		if values, ok := exec.ServiceParams.Get("traceparent"); ok && len(values) > 0 && values[0] != "" {
			return values[0]
		}
	}
	metadata, _ := hostipc.MetadataFromContext(ctx)
	return metadata["traceparent"]
}

func (f forwarder) Execute(ctx context.Context, exec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if exec == nil || exec.Message == nil {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		if exec.StoredTask == nil && !yield(a2a.NewSubmittedTask(exec, exec.Message), nil) {
			return
		}
		if !yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateWorking, nil), nil) {
			return
		}
		message := *exec.Message
		message.Metadata = copyMetadata(exec.Message.Metadata)
		var err error
		var proposal *oxp.Proposal
		if apiURL := os.Getenv("OXP_API_URL"); apiURL != "" && f.flowComponent() == "financial-adapter" {
			mas, readErr := os.ReadFile("/demo-state/mas-id")
			if readErr != nil {
				yield(nil, fmt.Errorf("demo MAS unavailable"))
				return
			}
			client := oxp.Client{APIURL: apiURL, OTLPURL: os.Getenv("OXP_OTLP_URL")}
			proposal, err = client.Begin(ctx, oxp.Reference{MASID: strings.TrimSpace(string(mas)), Source: "financial-ui", Destination: "loan-advisor"}, incomingTraceparent(ctx, exec))
			if err == nil {
				defer proposal.Close()
				ctx = hostipc.WithMetadata(proposal.Context, map[string]string{"traceparent": proposal.Traceparent()})
			}
		} else {
			ctx, err = ensureTraceparent(ctx)
		}
		if err != nil {
			yield(nil, err)
			return
		}
		logFlow(f.flowComponent(), "received", ctx, "protocol", "a2a")
		if f.sender == nil {
			logFlow(f.flowComponent(), "response", ctx, "outcome", "ERROR")
			yield(nil, fmt.Errorf("demo route sender is not configured"))
			return
		}
		if os.Getenv("OXP_API_URL") == "" && demoBlockPrompt(promptText(&message)) {
			armedContext, armErr := armDemoBlock(ctx, f.fixtureClient, f.fixtureURL)
			if armErr != nil {
				logFlow(f.flowComponent(), "response", ctx, "outcome", "ERROR")
				yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateFailed, a2a.NewMessageForTask(a2a.MessageRoleAgent, exec, a2a.NewTextPart("demo decision fixture unavailable"))), nil)
				return
			}
			ctx = armedContext
			logFlow(f.flowComponent(), "fixture_armed", ctx, "action", "BLOCK")
		}
		if apiURL := os.Getenv("OXP_API_URL"); apiURL != "" && f.flowComponent() == "financial-adapter" {
			message.Metadata["observe"] = map[string]any{"traceparent": proposal.Traceparent()}
			body, marshalErr := json.Marshal(message)
			if marshalErr != nil {
				yield(nil, marshalErr)
				return
			}
			client := oxp.Client{APIURL: apiURL, OTLPURL: os.Getenv("OXP_OTLP_URL")}
			publishCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			err = proposal.Publish(publishCtx, promptText(&message), body)
			if err == nil {
				err = client.WaitVisible(publishCtx, proposal.SpanID)
			}
			cancel()
			if err != nil {
				logFlow(f.flowComponent(), "oxp_unavailable", ctx)
				yield(nil, fmt.Errorf("OXP activity unavailable: %w", err))
				return
			}
			logFlow(f.flowComponent(), "oxp_visible", ctx, "phase", "proposed", "instrumentation", "otel-sdk")
		}
		logFlow(f.flowComponent(), "forward", ctx, "protocol", "a2a")
		// The outer HTTP A2A handler may return its task immediately to the
		// browser, but the trusted sender waits for its peer's terminal reply.
		result, err := f.sender.SendMessage(ctx, &a2a.SendMessageRequest{
			Message: &message,
			Config: &a2a.SendMessageConfig{
				AcceptedOutputModes: []string{"text/plain"},
				ReturnImmediately:   false,
			},
		})
		if err != nil {
			state, reason, outcome := a2a.TaskStateFailed, "authorization or execution unavailable", "DEGRADED"
			var failure *hostipc.DispatchError
			if errors.As(err, &failure) && failure.Code == "blocked" {
				state, reason, outcome = a2a.TaskStateRejected, "blocked by enforcement", "BLOCKED"
			}
			logFlow(f.flowComponent(), "response", ctx, "outcome", outcome)
			yield(a2a.NewStatusUpdateEvent(exec, state, a2a.NewMessageForTask(a2a.MessageRoleAgent, exec, a2a.NewTextPart(reason))), nil)
			return
		}
		if blockedResult(result) {
			logFlow(f.flowComponent(), "response", ctx, "outcome", "BLOCKED")
			yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateFailed, a2a.NewMessageForTask(a2a.MessageRoleAgent, exec, a2a.NewTextPart("blocked by enforcement"))), nil)
			return
		}
		logFlow(f.flowComponent(), "response", ctx, "outcome", "ALLOWED")
		if text := resultText(result); text != "" && !yield(a2a.NewArtifactEvent(exec, a2a.NewTextPart(text)), nil) {
			return
		}
		yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateCompleted, nil), nil)
	}
}

func (forwarder) Cancel(_ context.Context, exec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateCanceled, nil), nil)
	}
}

func copyMetadata(metadata map[string]any) map[string]any {
	copy := make(map[string]any, len(metadata)+1)
	for key, value := range metadata {
		copy[key] = value
	}
	return copy
}

func demoBlockPrompt(prompt string) bool {
	if strings.Contains(strings.ToLower(prompt), "new beneficiary") || strings.Contains(strings.ToLower(prompt), "novo beneficiário") {
		return true
	}
	return false
}

func armDemoBlock(ctx context.Context, client *http.Client, fixtureURL string) (context.Context, error) {
	if client == nil {
		client = http.DefaultClient
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(fixtureURL, "/")+"/demo/decisions/block", nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("arm demo decision: status %d", response.StatusCode)
	}
	var armed struct {
		Traceparent string `json:"traceparent"`
	}
	if err := json.NewDecoder(response.Body).Decode(&armed); err != nil {
		return nil, fmt.Errorf("decode demo decision: %w", err)
	}
	parts := strings.Split(armed.Traceparent, "-")
	if len(parts) != 4 || len(parts[1]) != 32 || len(parts[2]) != 16 {
		return nil, fmt.Errorf("invalid demo traceparent")
	}
	if _, err := hex.DecodeString(parts[1] + parts[2]); err != nil {
		return nil, fmt.Errorf("invalid demo traceparent: %w", err)
	}
	return hostipc.WithMetadata(ctx, map[string]string{"traceparent": armed.Traceparent}), nil
}

func promptText(message *a2a.Message) string {
	if message == nil {
		return ""
	}
	var parts []string
	for _, part := range message.Parts {
		if text, ok := part.Content.(a2a.Text); ok {
			parts = append(parts, string(text))
		}
	}
	return strings.Join(parts, " ")
}

func blockedResult(result a2a.SendMessageResult) bool {
	task, ok := result.(*a2a.Task)
	if !ok {
		return false
	}
	return task.Status.State == a2a.TaskStateFailed || task.Status.State == a2a.TaskStateRejected || task.Status.State == a2a.TaskStateCanceled
}

func resultText(result a2a.SendMessageResult) string {
	if task, ok := result.(*a2a.Task); ok {
		for _, artifact := range task.Artifacts {
			for _, part := range artifact.Parts {
				if text, ok := part.Content.(a2a.Text); ok {
					return string(text)
				}
			}
		}
	}
	if message, ok := result.(*a2a.Message); ok {
		for _, part := range message.Parts {
			if text, ok := part.Content.(a2a.Text); ok {
				return string(text)
			}
		}
	}
	return ""
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	adapter := forwarder{sender: hostSender{}, fixtureURL: env("DEMO_CE_FIXTURE_URL", "http://demo-fake-ce:18000"), fixtureClient: http.DefaultClient, component: "financial-adapter"}
	card := &a2a.AgentCard{
		Name: "Financial Assistant (SHADi sender authorization)", Version: "1.0.0",
		SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(env("AGENT_PUBLIC_URL", "http://localhost:5173/agent/"), a2a.TransportProtocolJSONRPC)},
	}
	mux := http.NewServeMux()
	mux.Handle("GET /agent/.well-known/agent-card.json", a2asrv.NewStaticAgentCardHandler(card))
	mux.Handle("POST /agent/", a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(adapter)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	log.Printf("Financial A2A adapter ready; private sender host -> direct SLIM")
	return http.ListenAndServe(":8080", mux)
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

var _ a2asrv.AgentExecutor = forwarder{}
