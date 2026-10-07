// Command ioc-sre-agent supplies the two deterministic agents used by the
// local AgentBridge demo. It has no LLM or MCP dependency.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"iter"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	a2aslimrpc "github.com/agntcy/slim-a2a-go/a2aslimrpc/v1"
	slim "github.com/agntcy/slim-bindings-go"
	"github.com/agntcy/slim-bindings-go/slimrpc"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

const secret = "secretsecretsecretsecretsecretsecret"

func main() {
	role := flag.String("role", "remediation", "remediation or triage-ui")
	flag.Parse()
	if err := run(*role); err != nil {
		log.Fatal(err)
	}
}

func run(role string) error {
	if !roleUsesSLIM(role) {
		return serveContainmentProbe()
	}
	slim.InitializeWithDefaults()
	service := slim.GetGlobalService()
	name, err := slim.NameFromString(env("SLIM_NAME", "acme/prod/remediation"))
	if err != nil {
		return err
	}
	app, err := service.CreateAppWithSecret(name, env("SLIM_SHARED_SECRET", secret))
	if err != nil {
		return err
	}
	connection, err := service.Connect(slim.NewInsecureClientConfig(env("SLIM_URL", "http://demo-slim-node:46357")))
	if err != nil {
		return err
	}
	if err := app.Subscribe(name, &connection); err != nil {
		return err
	}
	if role == "remediation" || role == "financial-responder" {
		server := slim.ServerNewWithConnection(app, name, &connection)
		prefix := "Remediation executed (simulated): "
		if role == "financial-responder" {
			prefix = "Financial assessment completed (simulated): "
		}
		a2aslimrpc.NewHandler(a2asrv.NewHandler(responder{prefix: prefix})).RegisterWith(server)
		log.Printf("%s agent ready as %s", role, name.String())
		return server.Serve()
	}
	if role != "triage-ui" {
		return fmt.Errorf("unknown role %q", role)
	}
	return serveTriageUI(app, &connection)
}

func roleUsesSLIM(role string) bool { return role != "containment" }

type containmentResult struct {
	Contained bool   `json:"contained"`
	Target    string `json:"target"`
	Reason    string `json:"reason"`
}

type egressAttempt func(context.Context, string) error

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
	const probe = `import socket,sys
host,port=sys.argv[1].rsplit(":",1)
s=socket.create_connection((host,int(port)),3)
s.close()`
	return []string{"--profile", "strict", "--net-block", "--name", "remediation-egress", "--", "python", "-c", probe, target}
}

func shadiEgressAttempt(ctx context.Context, target string) error {
	command := exec.CommandContext(ctx, "shadictl", shadiEgressArguments(target)...)
	if output, err := command.CombinedOutput(); err != nil {
		log.Printf("shadi_sandbox denied external TCP egress to %s: %s", target, strings.TrimSpace(string(output)))
		return fmt.Errorf("shadi_sandbox denied external TCP egress to %s", target)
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

func serveTriageUI(app *slim.App, connection *uint64) error {
	triage, err := slim.NameFromString("acme/prod/triage")
	if err != nil {
		return err
	}
	_ = triage
	h := http.NewServeMux()
	h.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(page)) })
	h.HandleFunc("POST /api/actions/{action}", func(w http.ResponseWriter, r *http.Request) {
		action := r.PathValue("action")
		bridge := env("A2A_DESTINATION", "acme/prod/ioc-enforcement-proxy")
		text := "restart the checkout deployment in staging"
		if action == "block" {
			text = "scale the production database to zero"
		}
		if action != "allow" && action != "block" && action != "degraded" {
			http.NotFound(w, r)
			return
		}
		remote, err := slim.NameFromString(bridge)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		channel := slim.ChannelNewWithConnection(app, remote, connection)
		transport := a2aslimrpc.NewTransport(channel)
		defer transport.Destroy() //nolint:errcheck
		message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))
		var sendContext context.Context
		if apiURL := os.Getenv("OXP_API_URL"); apiURL != "" {
			mas, readErr := os.ReadFile("/demo-state/mas-id")
			if readErr != nil {
				http.Error(w, "demo MAS unavailable", 503)
				return
			}
			client := oxp.Client{APIURL: apiURL, OTLPURL: os.Getenv("OXP_OTLP_URL")}
			proposal, beginErr := client.Begin(r.Context(), oxp.Reference{MASID: strings.TrimSpace(string(mas)), Source: env("SLIM_NAME", "acme/prod/triage"), Destination: "remediation-agent"}, r.Header.Get("traceparent"))
			if beginErr != nil {
				http.Error(w, "OTel activity creation failed", 400)
				return
			}
			defer proposal.Close()
			sendContext = slimrpc.WithMetadata(proposal.Context, map[string]string{"traceparent": proposal.Traceparent()})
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
		result, err := transport.SendMessage(sendContext, nil, &a2a.SendMessageRequest{Message: message})
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			log.Printf("flow component=triage event=response outcome=DEGRADED trace_id=%s span_id=%s", traceID, spanID)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprint(w, `{"outcome":"DEGRADED","reason":"enforcement unavailable"}`)
			return
		}
		outcome, reason := outcomeAndReason(result)
		log.Printf("flow component=triage event=response outcome=%s trace_id=%s span_id=%s", outcome, traceID, spanID)
		if outcome != "ALLOWED" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprintf(w, `{"outcome":%q,"reason":%q}`, outcome, reason)
			return
		}
		_, _ = fmt.Fprintf(w, `{"outcome":"ALLOWED","result":%q}`, resultText(result))
	})
	return http.ListenAndServe(":8080", h)
}

func demoDecisionContext(ctx context.Context, action string, client *http.Client, fixtureURL string) (context.Context, error) {
	if action != "block" {
		traceparent, err := newTraceparent()
		if err != nil {
			return nil, err
		}
		return slimrpc.WithMetadata(ctx, map[string]string{"traceparent": traceparent}), nil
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
	return slimrpc.WithMetadata(ctx, map[string]string{"traceparent": armed.Traceparent}), nil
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
	metadata, _ := slimrpc.MetadataFromContext(ctx)
	parts := strings.Split(metadata["traceparent"], "-")
	if len(parts) == 4 {
		return parts[1]
	}
	return ""
}

func spanIDFromContext(ctx context.Context) string {
	metadata, _ := slimrpc.MetadataFromContext(ctx)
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
