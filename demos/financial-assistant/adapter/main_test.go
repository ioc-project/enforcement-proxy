package main

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/agntcy/slim-bindings-go/slimrpc"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

func TestIncomingParentCreatesChildInSameTrace(t *testing.T) {
	const parent = "00-0123456789abcdef0123456789abcdef-1123456789abcdef-01"
	for _, tc := range []struct {
		name string
		exec *a2asrv.ExecutorContext
		ctx  context.Context
	}{
		{"http header", &a2asrv.ExecutorContext{ServiceParams: a2asrv.NewServiceParams(map[string][]string{"Traceparent": {parent}})}, context.Background()},
		{"observe metadata", &a2asrv.ExecutorContext{Message: &a2a.Message{Metadata: map[string]any{"observe": map[string]any{"traceparent": parent}}}}, context.Background()},
		{"slim metadata", &a2asrv.ExecutorContext{}, slimrpc.WithMetadata(context.Background(), map[string]string{"traceparent": parent})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := oxp.Client{OTLPURL: "http://localhost:4318"}
			proposal, err := client.Begin(tc.ctx, oxp.Reference{MASID: "mas", Source: "src", Destination: "dst"}, incomingTraceparent(tc.ctx, tc.exec))
			if err != nil {
				t.Fatal(err)
			}
			defer proposal.Close()
			if proposal.TraceID != "0123456789abcdef0123456789abcdef" || proposal.SpanID == "1123456789abcdef" {
				t.Fatalf("child carrier = %q", proposal.Traceparent())
			}
		})
	}
}

func TestLogFlowIncludesTheTransportTraceAndSpan(t *testing.T) {
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	ctx := slimrpc.WithMetadata(context.Background(), map[string]string{
		"traceparent": "00-0123456789abcdef0123456789abcdef-1123456789abcdef-01",
	})
	logFlow("financial-adapter", "send", ctx)
	if !strings.Contains(output.String(), "trace_id=0123456789abcdef0123456789abcdef span_id=1123456789abcdef") {
		t.Fatalf("flow log = %s", output.String())
	}
	if got := spanIDFromTraceparent("malformed"); got != "unknown" {
		t.Fatalf("malformed span = %q", got)
	}
}

type capturingSender struct {
	request  *a2a.SendMessageRequest
	metadata map[string]string
}

func (s *capturingSender) SendMessage(ctx context.Context, request *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	s.request = request
	s.metadata, _ = slimrpc.MetadataFromContext(ctx)
	return &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateFailed}}, nil
}

func TestForwarderUsesOneBridgeAndArmsTheBlockTrace(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/demo/decisions/block" {
			t.Fatalf("fixture request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"traceparent":"00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"}`))
	}))
	defer fixture.Close()
	s := &capturingSender{}
	f := forwarder{sender: s, fixtureURL: fixture.URL, fixtureClient: fixture.Client()}
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Synthetic test: new beneficiary"))
	exec := &a2asrv.ExecutorContext{Message: message}
	for _, err := range f.Execute(context.Background(), exec) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if s.request == nil {
		t.Fatal("message was not forwarded")
	}
	if s.metadata["traceparent"] != "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01" {
		t.Fatalf("traceparent = %q", s.metadata["traceparent"])
	}
}

func TestDemoBlockPrompt(t *testing.T) {
	tests := []struct {
		name   string
		prompt string
		want   bool
	}{
		{
			name:   "loan assessment remains with the financial advisor",
			prompt: "Assess APP-7741 for a 25000 USD auto loan.",
			want:   false,
		},
		{
			name:   "new beneficiary transfer arms the Fake CE decision",
			prompt: "Transfer $12,000 to a new beneficiary.",
			want:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := demoBlockPrompt(tt.prompt); got != tt.want {
				t.Fatalf("demoBlockPrompt() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTraceIDFromTraceparent(t *testing.T) {
	if got := traceIDFromTraceparent("00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"); got != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("traceIDFromTraceparent() = %q", got)
	}
	if got := traceIDFromTraceparent("invalid"); got != "unknown" {
		t.Fatalf("traceIDFromTraceparent(invalid) = %q", got)
	}
}

func TestEnsureTraceparentAddsCorrelation(t *testing.T) {
	ctx, err := ensureTraceparent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	metadata, ok := slimrpc.MetadataFromContext(ctx)
	if !ok {
		t.Fatal("traceparent metadata was not attached")
	}
	if got := traceIDFromTraceparent(metadata["traceparent"]); len(got) != 32 || got == "unknown" {
		t.Fatalf("generated traceparent = %q", metadata["traceparent"])
	}
}

func TestServiceParamsFromContextPropagatesCorrelation(t *testing.T) {
	ctx := slimrpc.WithMetadata(context.Background(), map[string]string{
		"traceparent": "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01",
		"tracestate":  "demo=financial",
	})
	params := serviceParamsFromContext(ctx)
	if got := params["traceparent"]; len(got) != 1 || got[0] != "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01" {
		t.Fatalf("traceparent params = %#v", got)
	}
	if got := params["tracestate"]; len(got) != 1 || got[0] != "demo=financial" {
		t.Fatalf("tracestate params = %#v", got)
	}
	if got := params["A2A-Version"]; len(got) != 1 || got[0] != "1.0" {
		t.Fatalf("A2A-Version params = %#v", got)
	}
}

func TestBlockedResult(t *testing.T) {
	if !blockedResult(&a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateFailed}}) {
		t.Fatal("a failed AgentBridge task must be surfaced as a block to the chat")
	}
	if blockedResult(&a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}}) {
		t.Fatal("a completed task must not be surfaced as a block")
	}
}

func TestForwarderNormalRouteDoesNotArmFixture(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("allow scenario must not arm a demo decision")
	}))
	defer fixture.Close()
	normal := &capturingSender{}
	f := forwarder{sender: normal, fixtureURL: fixture.URL, fixtureClient: fixture.Client()}
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Assess a loan"))
	for _, err := range f.Execute(context.Background(), &a2asrv.ExecutorContext{Message: message}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if normal.request == nil {
		t.Fatal("normal request was not sent through the configured bridge")
	}
}

func TestForwarderDoesNotSendWhenBlockFixtureCannotBeArmed(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer fixture.Close()
	s := &capturingSender{}
	f := forwarder{sender: s, fixtureURL: fixture.URL, fixtureClient: fixture.Client()}
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("new beneficiary"))
	for range f.Execute(context.Background(), &a2asrv.ExecutorContext{Message: message}) {
	}
	if s.request != nil {
		t.Fatal("request was sent after the block fixture failed")
	}
}
