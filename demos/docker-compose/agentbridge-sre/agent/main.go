// Command ioc-sre-agent supplies the two deterministic agents used by the
// local AgentBridge demo. It has no LLM or MCP dependency.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"iter"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

func main() {
	role := flag.String("role", "remediation", "remediation or triage-ui")
	healthURL := flag.String("health-url", "http://localhost:8080/healthz", "local readiness URL")
	flag.Parse()
	if *role == "healthcheck" {
		client := &http.Client{Timeout: 2 * time.Second}
		response, err := client.Get(*healthURL)
		if err != nil {
			log.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			log.Fatal("not ready")
		}
		return
	}
	if err := run(*role); err != nil {
		log.Fatal(err)
	}
}

func run(role string) error {
	if role == "containment-unavailable" {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
		mux.HandleFunc("GET /demo/egress", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"contained": false, "adapter": "envoy", "reason": "SHADi sandbox probe is not available in the Envoy flavour"})
		})
		return http.ListenAndServe(":8081", mux)
	}
	if !isApplicationRole(role) {
		return serveContainmentProbe()
	}
	if role == "remediation" {
		return http.ListenAndServe(":8080", remediationHandler(env("ADAPTER", "shadi")))
	}
	if role != "triage-ui" {
		return fmt.Errorf("unknown role %q", role)
	}
	return serveTriageUI()
}

func remediationHandler(adapter string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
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
		log.Printf("agent.executed agent=remediation-agent traceparent=%s", r.Header.Get("traceparent"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"response": "Remediation executed (simulated): " + messageText(&message)})
	}
	if adapter == "envoy" {
		mux.HandleFunc("POST /", execute)
	} else {
		mux.HandleFunc("POST /execute", execute)
	}
	return mux
}

func isApplicationRole(role string) bool { return role != "containment" }

type containmentResult struct {
	Contained bool   `json:"contained"`
	Target    string `json:"target"`
	Reason    string `json:"reason"`
}

type egressAttempt func(context.Context, string) error

var errKernelDenied = errors.New("SHADi kernel policy denied TCP egress")

func containmentHandler(target string, attempt egressAttempt) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /demo/egress", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		err := attempt(ctx, target)
		w.Header().Set("Content-Type", "application/json")
		if err == nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(containmentResult{Contained: false, Target: target, Reason: "external connection unexpectedly succeeded"})
			return
		}
		if !errors.Is(err, errKernelDenied) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(containmentResult{Contained: false, Target: target, Reason: "containment probe unavailable"})
			return
		}
		_ = json.NewEncoder(w).Encode(containmentResult{Contained: true, Target: target, Reason: err.Error()})
	})
	return mux
}

func serveContainmentProbe() error {
	address := env("CONTAINMENT_LISTEN_ADDRESS", ":8081")
	target := env("CONTAINMENT_EGRESS_TARGET", "example.com:443")
	log.Printf("SHADI containment probe listening on %s; denied target %s", address, target)
	return http.ListenAndServe(address, containmentHandler(target, shadiEgressAttempt))
}

func shadiEgressArguments(target string) []string {
	return []string{"probe", target}
}

func shadiEgressAttempt(ctx context.Context, target string) error {
	command := exec.CommandContext(ctx, "ioc-demo-shadi-host", shadiEgressArguments(target)...)
	if output, err := command.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 42 && strings.Contains(string(output), "kernel_denied") {
			return errKernelDenied
		}
		return fmt.Errorf("sandbox probe failed: %w", err)
	}
	return nil
}

type responder struct{ prefix string }

func (r responder) Execute(ctx context.Context, exec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		traceID := traceIDFromContext(ctx)
		spanID := spanIDFromContext(ctx)
		log.Printf("flow component=remediation event=received trace_id=%s span_id=%s", traceID, spanID)
		if exec.StoredTask == nil && !yield(a2a.NewSubmittedTask(exec, exec.Message), nil) {
			return
		}
		if !yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateWorking, nil), nil) {
			return
		}
		yield(a2a.NewArtifactEvent(exec, a2a.NewTextPart(r.prefix+messageText(exec.Message))), nil)
		yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateCompleted, nil), nil)
		log.Printf("flow component=remediation event=executed trace_id=%s span_id=%s outcome=ALLOW", traceID, spanID)
	}
}
func (responder) Cancel(_ context.Context, exec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		yield(a2a.NewStatusUpdateEvent(exec, a2a.TaskStateCanceled, nil), nil)
	}
}

func serveTriageUI() error {
	h := http.NewServeMux()
	h.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(page)) })
	h.HandleFunc("POST /api/actions/{action}", func(w http.ResponseWriter, r *http.Request) {
		action := r.PathValue("action")
		var err error
		text := "restart the checkout deployment in staging"
		if action == "block" {
			text = "scale the production database to zero"
		}
		if action != "allow" && action != "block" && action != "degraded" {
			http.NotFound(w, r)
			return
		}
		message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))
		var sendContext context.Context
		if apiURL := os.Getenv("OXP_API_URL"); apiURL != "" {
			mas, readErr := os.ReadFile("/demo-state/mas-id")
			if readErr != nil {
				http.Error(w, "demo MAS unavailable", 503)
				return
			}
			client := oxp.Client{APIURL: apiURL, OTLPURL: os.Getenv("OXP_OTLP_URL")}
			proposal, beginErr := client.Begin(r.Context(), oxp.Reference{MASID: strings.TrimSpace(string(mas)), Source: "triage", Destination: "remediation-agent"}, r.Header.Get("traceparent"))
			if beginErr != nil {
				http.Error(w, "OTel activity creation failed", 400)
				return
			}
			defer proposal.Close()
			sendContext = hostipc.WithMetadata(proposal.Context, map[string]string{"traceparent": proposal.Traceparent()})
			message.Metadata = map[string]any{"observe": map[string]any{"traceparent": proposal.Traceparent()}}
			body, marshalErr := json.Marshal(message)
			if marshalErr != nil {
				http.Error(w, "activity serialization failed", 503)
				return
			}
			publishCtx, cancel := context.WithTimeout(sendContext, 3*time.Second)
			err = proposal.Publish(publishCtx, text, body)
			if err == nil {
				err = client.WaitVisible(publishCtx, proposal.SpanID)
			}
			cancel()
			if err != nil {
				log.Printf("OXP publication unavailable: %v", err)
				http.Error(w, "OXP activity unavailable", 503)
				return
			}
			log.Printf("flow component=triage event=oxp_visible trace_id=%s span_id=%s phase=proposed instrumentation=otel-sdk", proposal.TraceID, proposal.SpanID)
		} else {
			sendContext, err = demoDecisionContext(r.Context(), action, http.DefaultClient, env("DEMO_CE_FIXTURE_URL", "http://demo-fake-ce:18000"))
			if err != nil {
				http.Error(w, "demo decision fixture unavailable", 503)
				return
			}
		}
		traceID, spanID := traceIDFromContext(sendContext), spanIDFromContext(sendContext)
		log.Printf("flow component=triage event=send action=%s trace_id=%s span_id=%s", strings.ToUpper(action), traceID, spanID)
		body, err := json.Marshal(message)
		if err != nil {
			http.Error(w, "invalid message", 400)
			return
		}
		metadata, _ := hostipc.MetadataFromContext(sendContext)
		var result string
		if env("ADAPTER", "shadi") == "envoy" {
			result, err = hostipc.SendHTTP(sendContext, env("ENVOY_URL", "https://envoy:8443/remediation-agent"), env("ENVOY_CREDENTIALS", "/credentials"), string(body), metadata["traceparent"])
		} else {
			result, err = hostipc.Send(sendContext, env("HOST_SOCKET", "/run/host/send.sock"), "remediation-agent", string(body), metadata["traceparent"])
		}
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			var failure *hostipc.DispatchError
			if errors.As(err, &failure) && failure.Code == "blocked" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = fmt.Fprint(w, `{"outcome":"BLOCKED","reason":"blocked by enforcement"}`)
				return
			}
			log.Printf("flow component=triage event=response outcome=DEGRADED trace_id=%s span_id=%s", traceID, spanID)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprint(w, `{"outcome":"DEGRADED","reason":"enforcement unavailable"}`)
			return
		}
		log.Printf("flow component=triage event=response outcome=ALLOWED trace_id=%s span_id=%s", traceID, spanID)
		_, _ = fmt.Fprintf(w, `{"outcome":"ALLOWED","result":%q}`, result)
	})
	return http.ListenAndServe(":8080", h)
}

func demoDecisionContext(ctx context.Context, action string, client *http.Client, fixtureURL string) (context.Context, error) {
	if action != "block" {
		traceparent, err := newTraceparent()
		if err != nil {
			return nil, err
		}
		return hostipc.WithMetadata(ctx, map[string]string{"traceparent": traceparent}), nil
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

func newTraceparent() (string, error) {
	traceID := make([]byte, 16)
	spanID := make([]byte, 8)
	if _, err := rand.Read(traceID); err != nil {
		return "", fmt.Errorf("generate trace ID: %w", err)
	}
	if _, err := rand.Read(spanID); err != nil {
		return "", fmt.Errorf("generate span ID: %w", err)
	}
	return fmt.Sprintf("00-%s-%s-01", hex.EncodeToString(traceID), hex.EncodeToString(spanID)), nil
}

func traceIDFromContext(ctx context.Context) string {
	metadata, _ := hostipc.MetadataFromContext(ctx)
	parts := strings.Split(metadata["traceparent"], "-")
	if len(parts) == 4 {
		return parts[1]
	}
	return ""
}

func spanIDFromContext(ctx context.Context) string {
	metadata, _ := hostipc.MetadataFromContext(ctx)
	parts := strings.Split(metadata["traceparent"], "-")
	if len(parts) == 4 && len(parts[1]) == 32 && len(parts[2]) == 16 {
		if _, err := hex.DecodeString(parts[1] + parts[2]); err == nil {
			return parts[2]
		}
	}
	return ""
}

func messageText(msg *a2a.Message) string {
	if msg != nil {
		for _, p := range msg.Parts {
			if t, ok := p.Content.(a2a.Text); ok {
				return string(t)
			}
		}
	}
	return ""
}
func resultText(result a2a.SendMessageResult) string {
	if task, ok := result.(*a2a.Task); ok {
		for _, a := range task.Artifacts {
			for _, p := range a.Parts {
				if t, ok := p.Content.(a2a.Text); ok {
					return string(t)
				}
			}
		}
	}
	return "completed"
}

func outcomeFromResult(result a2a.SendMessageResult) string {
	outcome, _ := outcomeAndReason(result)
	return outcome
}

func outcomeAndReason(result a2a.SendMessageResult) (string, string) {
	if task, ok := result.(*a2a.Task); ok {
		switch task.Status.State {
		case a2a.TaskStateFailed, a2a.TaskStateRejected, a2a.TaskStateCanceled:
			reason := messageText(task.Status.Message)
			if reason == "enforcement unavailable" {
				return "DEGRADED", reason
			}
			if reason == "" {
				reason = "blocked by enforcement"
			}
			return "BLOCKED", reason
		}
	}
	return "ALLOWED", ""
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

const page = `<!doctype html><title>OpenMic AgentBridge demo</title><style>body{font:18px system-ui;margin:4rem;max-width:48rem}button{padding:1rem;margin-right:1rem}pre{padding:1rem;background:#111;color:#0f8}</style><h1>SRE AgentBridge</h1><p>A2A over SLIM → CFN → Fake CE → audit</p><button onclick="run('allow')">Restart checkout (allow)</button><button onclick="run('block')">Scale production DB to zero (block)</button><pre id=o>Choose an operation.</pre><script>async function run(x){let r=await fetch('/api/actions/'+x,{method:'POST'});o.textContent=await r.text()}</script>`
