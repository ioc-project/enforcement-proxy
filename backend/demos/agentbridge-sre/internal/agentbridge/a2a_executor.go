//go:build demo

package agentbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	slimrpc "github.com/agntcy/slim-bindings-go/slimrpc"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// SendMessage is the subset of an A2A client that the bridge uses to create
// its second, outbound SLIMRPC session.
type SendMessage interface {
	SendMessage(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error)
}

// Executor turns an inbound A2A request into a mediated outbound request. Its
// fixed addresses are deployment configuration; it never infers a destination
// or a policy outcome from the message content.
type Executor struct {
	Relay    Relay
	Sender   SendMessage
	Metadata mediation.Metadata
}

// DemoDestinationMetadataKey is an explicit, structured operation destination
// chosen by the demo caller. It is routing input, never policy: the bridge
// still submits it to CF and applies only CF's returned disposition.
const DemoDestinationMetadataKey = "demo.policy_target"

var _ a2asrv.AgentExecutor = (*Executor)(nil)

func (e *Executor) Execute(ctx context.Context, execCtx *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if e.Sender == nil {
			yield(nil, fmt.Errorf("agentbridge: remote A2A sender is required"))
			return
		}
		if execCtx == nil || execCtx.Message == nil {
			yield(nil, a2a.ErrInvalidParams)
			return
		}
		if execCtx.StoredTask == nil && !yield(a2a.NewSubmittedTask(execCtx, execCtx.Message), nil) {
			return
		}
		if !yield(a2a.NewStatusUpdateEvent(execCtx, a2a.TaskStateWorking, nil), nil) {
			return
		}

		body, err := json.Marshal(execCtx.Message)
		if err != nil {
			yield(nil, fmt.Errorf("agentbridge: encode A2A message: %w", err))
			return
		}
		metadata := metadataForMessage(e.Metadata, execCtx.Message)
		if sessionID, ok := slimrpc.SessionIdFromContext(ctx); ok {
			metadata.Extra[cf.KeySLIMSessionID] = sessionID
		}
		var result a2a.SendMessageResult
		err = e.Relay.Forward(ctx, mediation.Input{
			Metadata: metadata, TraceID: execCtx.Message.ID, ContentType: "application/json", Body: body,
		}, func(ctx context.Context) error {
			result, err = e.Sender.SendMessage(ctx, &a2a.SendMessageRequest{Message: execCtx.Message})
			return err
		})
		if err != nil {
			message := "enforcement unavailable"
			if err == ErrBlocked {
				message = "blocked by enforcement"
			}
			// A2A status carries an explicit failure reason; callers never infer a
			// block from a timeout or a missing response.
			yield(a2a.NewStatusUpdateEvent(execCtx, a2a.TaskStateFailed, a2a.NewMessageForTask(a2a.MessageRoleAgent, execCtx, a2a.NewTextPart(message))), nil)
			return
		}
		if text := resultText(result); text != "" && !yield(a2a.NewArtifactEvent(execCtx, a2a.NewTextPart(text)), nil) {
			return
		}
		yield(a2a.NewStatusUpdateEvent(execCtx, a2a.TaskStateCompleted, nil), nil)
	}
}

// metadataForMessage keeps the physical SLIM route distinct from the logical
// policy target used by the deterministic Fake CE. The latter may select a
// demo policy, but it must never rewrite the addressing evidence in extra.
func metadataForMessage(base mediation.Metadata, message *a2a.Message) mediation.Metadata {
	metadata := base
	metadata.Transport = cf.TransportSLIM
	metadata.Extra = cloneExtra(metadata.Extra)
	if message != nil {
		if destination, ok := message.Metadata[DemoDestinationMetadataKey].(string); ok && destination != "" {
			metadata.DestinationAgentID = destination
		}
	}
	return metadata
}

func (e *Executor) Cancel(_ context.Context, execCtx *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		yield(a2a.NewStatusUpdateEvent(execCtx, a2a.TaskStateCanceled, nil), nil)
	}
}

func cloneExtra(extra map[string]string) map[string]string {
	copy := make(map[string]string, len(extra)+1)
	for key, value := range extra {
		copy[key] = value
	}
	return copy
}

func resultText(result a2a.SendMessageResult) string {
	switch value := result.(type) {
	case *a2a.Message:
		return textFromParts(value.Parts)
	case *a2a.Task:
		for _, artifact := range value.Artifacts {
			if text := textFromParts(artifact.Parts); text != "" {
				return text
			}
		}
	}
	return ""
}

func textFromParts(parts a2a.ContentParts) string {
	for _, part := range parts {
		if text, ok := part.Content.(a2a.Text); ok {
			return string(text)
		}
	}
	return ""
}
