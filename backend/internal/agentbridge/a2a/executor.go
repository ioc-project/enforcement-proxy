package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// Sender is the outbound, non-streaming A2A operation owned by the transport.
type Sender interface {
	SendMessage(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error)
}

// Executor adapts the AgentBridge relay to a fixed operator-owned route. Configuration
// is immutable after startup; request metadata cannot select policy identities.
type Executor struct {
	Mediation    mediation.Service
	Sender       Sender
	Route        agentbridge.Route
	SessionID    func(context.Context) (string, bool)
	Correlate    func(context.Context) (context.Context, string, error)
	MaxBodyBytes int
	Timeout      time.Duration
}

func (e *Executor) Validate() error {
	if err := e.Route.Validate(); err != nil {
		return err
	}
	if e.Sender == nil || e.Mediation.CF == nil || e.Mediation.Store == nil || e.SessionID == nil || e.Correlate == nil {
		return fmt.Errorf("agentbridge: sender, CF, journal, session and trace resolvers are required")
	}
	if e.MaxBodyBytes <= 0 || e.Timeout <= 0 {
		return fmt.Errorf("agentbridge: positive body limit and timeout are required")
	}
	return nil
}

func (e *Executor) Execute(parent context.Context, execution *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if err := e.Validate(); err != nil {
			yield(nil, err)
			return
		}
		if execution == nil || execution.Message == nil {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		ctx, cancel := context.WithTimeout(parent, e.Timeout)
		defer cancel()
		if err := ctx.Err(); err != nil {
			yield(nil, err)
			return
		}
		session, ok := e.SessionID(ctx)
		if !ok || session == "" {
			yield(nil, fmt.Errorf("agentbridge: SLIM session ID is required"))
			return
		}
		body, err := json.Marshal(execution.Message)
		if err != nil {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		if len(body) > e.MaxBodyBytes {
			yield(nil, fmt.Errorf("%w: A2A message exceeds configured body limit", a2a.ErrInvalidParams))
			return
		}
		ctx, traceID, err := e.Correlate(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		if ctx == nil || traceID == "" {
			yield(nil, fmt.Errorf("agentbridge: trace correlation is required"))
			return
		}
		var activityMetadata map[string]any
		if observe, present := execution.Message.Metadata["observe"]; present {
			var ok bool
			activityMetadata, ok = observe.(map[string]any)
			if !ok || activityMetadata == nil {
				yield(nil, fmt.Errorf("agentbridge: invalid observe metadata"))
				return
			}
		}
		traceID, spanID, err := mediation.ActivityReference(ctx, activityMetadata)
		if err != nil {
			yield(nil, err)
			return
		}
		slog.Info("flow", "component", "agentbridge", "event", "received", "trace_id", traceID, "span_id", spanID, "protocol", "a2a")
		if execution.StoredTask == nil && !yield(a2a.NewSubmittedTask(execution, execution.Message), nil) {
			return
		}
		if !yield(a2a.NewStatusUpdateEvent(execution, a2a.TaskStateWorking, nil), nil) {
			return
		}
		metadata := e.Route.Metadata(session)
		metadata.Protocol, metadata.Route, metadata.ItemKind = "a2a", "SendMessage", "a2a.message"
		metadata.Extra[cf.KeyItemKind] = cf.ItemKindL9Message
		decision, err := e.Mediation.Mediate(ctx, mediation.Input{Metadata: metadata, TraceID: traceID, SpanID: spanID, ContentType: "application/json", Body: body})
		slog.Info("flow", "component", "agentbridge", "event", "decision", "trace_id", traceID, "span_id", spanID, "action", strings.ToUpper(string(decision.Record.ReturnedDisposition)))
		// Record once on every mediated path, including downstream transport errors.
		// The journal is asynchronous; its failure must not change the disposition.
		defer func() {
			if err := e.Mediation.RecordFinal(context.WithoutCancel(ctx), decision.Record); err != nil {
				slog.Warn("agentbridge: audit enqueue failed", "trace_id", traceID, "span_id", spanID, "error", err)
			}
		}()
		fail := func(reason string) {
			yield(a2a.NewStatusUpdateEvent(execution, a2a.TaskStateFailed, a2a.NewMessageForTask(a2a.MessageRoleAgent, execution, a2a.NewTextPart(reason))), nil)
		}
		if err != nil {
			if errors.Is(err, mediation.ErrInvalidInput) {
				fail("invalid enforcement input")
			} else if errors.Is(err, mediation.ErrUnsupportedDisposition) {
				fail("unsupported enforcement disposition")
			} else {
				fail("enforcement unavailable")
			}
			return
		}
		if !decision.Allow {
			slog.Info("flow", "component", "agentbridge", "event", "blocked", "trace_id", traceID, "span_id", spanID, "action", "BLOCK", "upstream", "NOT_CALLED")
			fail("blocked by enforcement")
			return
		}
		if ctx.Err() != nil {
			decision.Record.AppliedOutcome = req.OutcomeDegraded
			decision.Record.DegradationReason = "canceled_before_upstream"
			decision.Record.UpstreamInvocation = req.UpstreamNotCalled
			fail("request canceled before upstream invocation")
			return
		}
		slog.Info("flow", "component", "agentbridge", "event", "forward", "trace_id", traceID, "span_id", spanID, "action", "ALLOW", "upstream", e.Route.Destination)
		result, err := e.Sender.SendMessage(ctx, &a2a.SendMessageRequest{Message: execution.Message, Config: &a2a.SendMessageConfig{ReturnImmediately: false}})
		if err != nil {
			fail("upstream request failed")
			return
		}
		decision.Record.UpstreamInvocation = req.UpstreamCompleted
		var completionMessage *a2a.Message
		switch value := result.(type) {
		case *a2a.Message:
			if value == nil {
				fail("invalid upstream response")
				return
			}
			if !yield(a2a.NewArtifactEvent(execution, value.Parts...), nil) {
				return
			}
		case *a2a.Task:
			if value == nil {
				fail("invalid upstream response")
				return
			}
			if value.Status.State != a2a.TaskStateCompleted {
				fail("upstream task did not complete")
				return
			}
			if value.Status.Message != nil {
				message := *value.Status.Message
				message.TaskID = execution.TaskID
				message.ContextID = execution.ContextID
				completionMessage = &message
			}
			for _, artifact := range value.Artifacts {
				if artifact != nil {
					event := a2a.NewArtifactEvent(execution)
					event.Artifact = artifact
					if !yield(event, nil) {
						return
					}
				}
			}
		default:
			fail("invalid upstream response")
			return
		}
		yield(a2a.NewStatusUpdateEvent(execution, a2a.TaskStateCompleted, completionMessage), nil)
	}
}

// Do not acknowledge cancellation we cannot propagate to the remote task.
// Request deadlines still bound CF and downstream I/O.
func (e *Executor) Cancel(_ context.Context, _ *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) { yield(nil, a2a.ErrTaskNotCancelable) }
}

var _ a2asrv.AgentExecutor = (*Executor)(nil)
