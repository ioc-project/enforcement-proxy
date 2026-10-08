// noa-agent translates the governed A2A/SLIM delegation into one NOA HTTP call.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"iter"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

func main() {
	role := flag.String("role", "adapter", "adapter or caller")
	flag.Parse()
	if err := run(*role); err != nil {
		log.Fatal(err)
	}
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func run(role string) error {
	if role != "caller" && role != "adapter" {
		return fmt.Errorf("invalid role %q", role)
	}
	if role == "caller" && (os.Getenv("OXP_API_URL") == "" || os.Getenv("OXP_OTLP_URL") == "") {
		return fmt.Errorf("NOA white-box caller requires OXP_API_URL and OXP_OTLP_URL")
	}
	if role == "caller" {
		return http.ListenAndServe(":8080", callerHandler(func(ctx context.Context, request *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
			body, err := json.Marshal(request.Message)
			if err != nil {
				return nil, err
			}
			metadata, _ := hostipc.MetadataFromContext(ctx)
			var text string
			if env("ADAPTER", "shadi") == "envoy" {
				text, err = hostipc.SendHTTP(ctx, env("ENVOY_URL", "https://envoy:8443/noa-planner"), env("ENVOY_CREDENTIALS", "/credentials"), string(body), metadata["traceparent"])
			} else {
				text, err = hostipc.Send(ctx, env("HOST_SOCKET", "/run/host/send.sock"), "noa-planner", string(body), metadata["traceparent"])
			}
			if err != nil {
				return nil, err
			}
			return &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}, Artifacts: []*a2a.Artifact{{Parts: []*a2a.Part{a2a.NewTextPart(text)}}}}, nil
		}))
	}
	client := &noaClient{url: env("NOA_URL", "http://noa-trip-planner:8125"), http: boundedHTTPClient(150 * time.Second)}
	return http.ListenAndServe(":8081", adapterHandler(client, env("ADAPTER", "shadi")))
}

func adapterHandler(client *noaClient, adapter string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"http_attempts": client.calls.Load()})
	})
	execute := func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
		if err != nil || (adapter == "envoy" && hostipc.ValidateHTTPActivity(body, r.Header.Get("traceparent")) != nil) {
			http.Error(w, "invalid held activity", 400)
			return
		}
		var message a2a.Message
		if json.Unmarshal(body, &message) != nil || messageText(&message) == "" {
			http.Error(w, "invalid A2A message", 400)
			return
		}
		thread, _ := message.Metadata["noa_thread_id"].(string)
		if thread == "" {
			thread = string(message.ID)
		}
		ctx := hostipc.WithMetadata(r.Context(), map[string]string{"traceparent": r.Header.Get("traceparent")})
		answer, err := client.ask(ctx, messageText(&message), thread)
		if err != nil {
			http.Error(w, "NOA upstream failed", 502)
			return
		}
		writeJSON(w, 200, map[string]string{"response": answer})
	}
	if adapter == "envoy" {
		mux.HandleFunc("POST /", execute)
	} else {
		mux.HandleFunc("POST /execute", execute)
	}
	return mux
}

type noaExecutor struct{ client *noaClient }

func (e noaExecutor) Execute(ctx context.Context, exec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if exec == nil || exec.Message == nil {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		question := messageText(exec.Message)
		if strings.TrimSpace(question) == "" {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		if exec.StoredTask == nil && !yield(a2a.NewSubmittedTask(exec, exec.Message), nil) {
			return
		}
		if !yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateWorking, nil), nil) {
			return
		}
		thread, _ := exec.Message.Metadata["noa_thread_id"].(string)
		if thread == "" {
			thread = string(exec.Message.ID)
		}
		answer, err := e.client.ask(ctx, question, thread)
		if err != nil {
			log.Printf("NOA call failed: %v", err)
			yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateFailed, a2a.NewMessageForTask(a2a.MessageRoleAgent, exec, a2a.NewTextPart("NOA upstream failed"))), nil)
			return
		}
		if !yield(a2a.NewArtifactEvent(exec, a2a.NewTextPart(answer)), nil) {
			return
		}
		yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateCompleted, nil), nil)
	}
}

func (noaExecutor) Cancel(_ context.Context, exec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		yield(nil, a2a.ErrTaskNotCancelable)
	}
}

func messageText(message *a2a.Message) string {
	if message == nil {
		return ""
	}
	var parts []string
	for _, part := range message.Parts {
		if text, ok := part.Content.(a2a.Text); ok {
			parts = append(parts, string(text))
		}
	}
	return strings.Join(parts, "\n")
}

type sendFunc func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error)

func callerHandler(send sendFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /api/ask", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Question string `json:"question"`
			Thread   string `json:"thread_id"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			http.Error(w, "one JSON object required", 400)
			return
		}
		if strings.TrimSpace(input.Question) == "" || len(input.Question) > 8000 || len(input.Thread) > 128 {
			http.Error(w, "valid question required", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
		defer cancel()
		message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(input.Question))
		if input.Thread == "" {
			input.Thread = string(message.ID)
		}
		message.Metadata = map[string]any{"noa_thread_id": input.Thread}
		if apiURL := os.Getenv("OXP_API_URL"); apiURL != "" {
			mas, err := os.ReadFile(env("MAS_ID_FILE", "/demo-state/mas-id"))
			if err != nil {
				writeJSON(w, 503, map[string]any{"outcome": "CONTEXT_UNAVAILABLE", "reason": "demo MAS unavailable"})
				return
			}
			client := oxp.Client{APIURL: apiURL, OTLPURL: os.Getenv("OXP_OTLP_URL")}
			proposal, err := client.Begin(ctx, oxp.Reference{MASID: strings.TrimSpace(string(mas)), Source: "noa-caller", Destination: "noa-planner"}, r.Header.Get("traceparent"))
			if err != nil {
				writeJSON(w, 400, map[string]any{"outcome": "INVALID_CONTEXT", "reason": "invalid activity parent or scope"})
				return
			}
			defer proposal.Close()
			ctx = hostipc.WithMetadata(proposal.Context, map[string]string{"traceparent": proposal.Traceparent()})
			message.Metadata["observe"] = map[string]any{"traceparent": proposal.Traceparent()}
			body, err := json.Marshal(message)
			if err != nil {
				writeJSON(w, 503, map[string]any{"outcome": "CONTEXT_UNAVAILABLE", "reason": "activity serialization failed"})
				return
			}
			publishCtx, publishCancel := context.WithTimeout(ctx, 3*time.Second)
			err = proposal.Publish(publishCtx, input.Question, body)
			if err == nil {
				err = client.WaitVisible(publishCtx, proposal.SpanID)
			}
			publishCancel()
			if err != nil {
				log.Printf("flow component=noa-caller event=oxp_unavailable trace_id=%s span_id=%s", proposal.TraceID, proposal.SpanID)
				writeJSON(w, 503, map[string]any{"outcome": "CONTEXT_UNAVAILABLE", "reason": "OXP proposed activity unavailable"})
				return
			}
			log.Printf("flow component=noa-caller event=oxp_visible trace_id=%s span_id=%s phase=proposed instrumentation=otel-sdk", proposal.TraceID, proposal.SpanID)
		}
		result, err := send(ctx, &a2a.SendMessageRequest{Message: message, Config: &a2a.SendMessageConfig{ReturnImmediately: false}})
		if err != nil {
			var failure *hostipc.DispatchError
			if errors.As(err, &failure) && failure.Code == "upstream_error" {
				writeJSON(w, 502, map[string]any{"outcome": "UPSTREAM_ERROR", "reason": "NOA upstream failed"})
				return
			}
			if errors.As(err, &failure) && failure.Code == "blocked" {
				writeJSON(w, 403, map[string]any{"outcome": "BLOCKED", "reason": "blocked by enforcement"})
				return
			}
			writeJSON(w, 503, map[string]any{"outcome": "TRANSPORT_ERROR", "reason": "A2A/SLIM request failed"})
			return
		}
		status, output := summarize(result)
		output["thread_id"] = input.Thread
		writeJSON(w, status, output)
	})
	return mux
}

func summarize(result a2a.SendMessageResult) (int, map[string]any) {
	task, ok := result.(*a2a.Task)
	if !ok {
		return 502, map[string]any{"outcome": "UPSTREAM_ERROR", "reason": "unexpected A2A result"}
	}
	reason := messageText(task.Status.Message)
	if task.Status.State != a2a.TaskStateCompleted {
		switch reason {
		case "blocked by enforcement":
			return 403, map[string]any{"outcome": "BLOCKED", "reason": reason}
		case "enforcement unavailable":
			return 503, map[string]any{"outcome": "DEGRADED", "reason": reason}
		default:
			return 502, map[string]any{"outcome": "UPSTREAM_ERROR", "reason": "NOA did not complete the request"}
		}
	}
	var answer []string
	for _, artifact := range task.Artifacts {
		for _, part := range artifact.Parts {
			if text, ok := part.Content.(a2a.Text); ok {
				answer = append(answer, string(text))
			}
		}
	}
	return 200, map[string]any{"outcome": "ALLOWED", "result": strings.Join(answer, "\n")}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
