//go:build slim

package slim

import (
	"context"
	"iter"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	a2aslimrpc "github.com/agntcy/slim-a2a-go/a2aslimrpc/v1"
	slim "github.com/agntcy/slim-bindings-go"
	"github.com/agntcy/slim-bindings-go/slimrpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	adapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	a2aadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge/a2a"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type transportCF struct {
	mode     atomic.Int32
	requests chan cf.Request
}

func (c *transportCF) GetDisposition(_ context.Context, r cf.Request) (req.Action, error) {
	c.requests <- r
	switch c.mode.Load() {
	case 1:
		return req.ActionBlock, nil
	case 2:
		return "", status.Error(codes.Unavailable, "CF unavailable")
	}
	return req.ActionAllow, nil
}
func (*transportCF) Close() error { return nil }

type transportJournal chan req.Record

func (j transportJournal) Create(_ context.Context, r req.Record) error { j <- r; return nil }

type echoExecutor struct {
	calls    atomic.Int32
	metadata chan map[string]string
}

func (e *echoExecutor) Execute(ctx context.Context, x *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		e.calls.Add(1)
		metadata, _ := slimrpc.MetadataFromContext(ctx)
		e.metadata <- metadata
		yield(a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("first"), a2a.NewTextPart("second")), nil)
	}
}
func (*echoExecutor) Cancel(context.Context, *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) { yield(nil, a2a.ErrTaskNotCancelable) }
}

// Uses real SLIM native sessions in one process, with CF and journal test doubles.
// It does not claim network, production CF, admission-control or MLS validation.
func TestSLIMRelayDisposition(t *testing.T) {
	slim.InitializeWithDefaults()
	svc := slim.GetGlobalService()
	defer svc.Destroy()
	secret := testSecret(t)
	newApp := func(id string) (*slim.Name, *slim.App) {
		t.Helper()
		name := slim.NewName("ioc", "relay-test", id)
		app, err := svc.CreateAppWithSecret(name, secret)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { app.Destroy(); name.Destroy() })
		return name, app
	}
	targetName, targetApp := newApp("target")
	bridgeName, bridgeApp := newApp("bridge")
	_, callerApp := newApp("caller")
	start := func(app *slim.App, name *slim.Name, executor a2asrv.AgentExecutor) {
		t.Helper()
		server := slim.NewServer(app, name)
		handler := a2asrv.NewHandler(executor)
		if bridgeExecutor, ok := executor.(*a2aadapter.Executor); ok {
			handler = a2aadapter.NewHandler(bridgeExecutor)
		}
		a2aslimrpc.NewHandler(handler).RegisterWith(server)
		done := make(chan error, 1)
		go func() { done <- server.Serve() }()
		t.Cleanup(func() {
			server.Shutdown()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("SLIM shutdown timed out")
				return
			}
			server.Destroy()
		})
	}
	echo := &echoExecutor{metadata: make(chan map[string]string, 8)}
	start(targetApp, targetName, echo)
	downstream := a2aslimrpc.NewTransport(slim.NewChannel(bridgeApp, targetName))
	t.Cleanup(func() { _ = downstream.Destroy() })
	client := &transportCF{requests: make(chan cf.Request, 8)}
	journal := make(transportJournal, 8)
	executor := &a2aadapter.Executor{Route: adapter.Route{MASID: "test-mas", Source: "ioc/relay-test/caller", Bridge: "ioc/relay-test/bridge", Destination: "ioc/relay-test/target"}, Mediation: mediation.Service{CF: client, Store: journal}, Sender: slimSender{transport: downstream}, SessionID: slimrpc.SessionIdFromContext, Correlate: correlate, Timeout: 3 * time.Second, MaxBodyBytes: 4096}
	start(bridgeApp, bridgeName, executor)
	caller := a2aslimrpc.NewTransport(slim.NewChannel(callerApp, bridgeName))
	t.Cleanup(func() { _ = caller.Destroy() })
	// The SDK exposes no ready signal; match its own in-process transport tests.
	time.Sleep(20 * time.Millisecond)
	for _, tt := range []struct {
		name    string
		mode    int32
		state   a2a.TaskState
		outcome req.Outcome
		calls   int32
		parent  string
	}{
		{"allow", 0, a2a.TaskStateCompleted, req.OutcomeAllowed, 1, "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"},
		{"block", 1, a2a.TaskStateFailed, req.OutcomeBlocked, 1, "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"},
		{"CF unavailable", 2, a2a.TaskStateFailed, req.OutcomeDegraded, 1, "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"},
		{"generate absent trace", 0, a2a.TaskStateCompleted, req.OutcomeAllowed, 2, ""},
		{"replace invalid trace", 0, a2a.TaskStateCompleted, req.OutcomeAllowed, 3, "invalid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client.mode.Store(tt.mode)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ctx = slimrpc.WithMetadata(ctx, map[string]string{"traceparent": tt.parent})
			result, err := caller.SendMessage(ctx, nil, &a2a.SendMessageRequest{Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("hello")), Config: &a2a.SendMessageConfig{ReturnImmediately: false}})
			if err != nil {
				t.Fatal(err)
			}
			task, ok := result.(*a2a.Task)
			if !ok || task.Status.State != tt.state {
				t.Fatalf("result=%+v", result)
			}
			if tt.mode == 0 && (len(task.Artifacts) != 1 || len(task.Artifacts[0].Parts) != 2) {
				t.Fatalf("artifacts=%+v", task.Artifacts)
			}
			if got := echo.calls.Load(); got != tt.calls {
				t.Fatalf("destination called %d times, want %d", got, tt.calls)
			}
			var traceID string
			select {
			case record := <-journal:
				if len(record.TraceID) != 32 {
					t.Fatalf("invalid audit trace %q", record.TraceID)
				}
				traceID = record.TraceID
				if record.AppliedOutcome != tt.outcome {
					t.Fatalf("audit=%+v", record)
				}
			case <-ctx.Done():
				t.Fatal("missing final audit")
			}
			select {
			case request := <-client.requests:
				if request.TraceID != traceID {
					t.Fatalf("CF/audit trace mismatch %q/%q", request.TraceID, traceID)
				}
				if len(request.SpanID) != 16 || (tt.parent != "" && tt.parent != "invalid" && request.SpanID != "0123456789abcdef") {
					t.Fatalf("CF lost span reference: %+v", request)
				}
				if tt.parent != "" && tt.parent != "invalid" && traceID != "0123456789abcdef0123456789abcdef" {
					t.Fatal("lost incoming trace")
				}
				if request.Extra[cf.KeySLIMSessionID] == "" || request.Extra[cf.KeyTransport] != cf.TransportSLIM {
					t.Fatalf("metadata=%+v", request.Extra)
				}
			case <-ctx.Done():
				t.Fatal("missing CF request")
			}
			if tt.mode == 0 {
				select {
				case metadata := <-echo.metadata:
					parent := metadata["traceparent"]
					if len(parent) != 55 || parent[3:35] != traceID {
						t.Fatalf("forwarded trace %q differs from CF/audit %q", parent, traceID)
					}
				case <-ctx.Done():
					t.Fatal("missing downstream trace")
				}
			}
		})
	}
}
