package agentbridge

import (
	"context"
	"iter"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

// NewHandler serves one-shot, blocking A2A messages. Each call owns its SDK task
// store: full messages and artifacts are released after execution, not retained
// indefinitely by a process-wide store. Task retrieval/continuations are not a
// supported relay operation.
func NewHandler(executor *Executor) a2asrv.RequestHandler {
	return &oneShotHandler{RequestHandler: a2asrv.NewHandler(executor), executor: executor}
}

type oneShotHandler struct {
	a2asrv.RequestHandler // Empty store for task-not-found and unsupported methods.
	executor              *Executor
}

func (h *oneShotHandler) SendMessage(ctx context.Context, r *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	if r == nil || r.Message == nil {
		return nil, a2a.ErrInvalidParams
	}
	if r.Message.TaskID != "" || len(r.Message.ReferenceTasks) > 0 {
		return nil, a2a.ErrUnsupportedOperation
	}
	if r.Config != nil && (r.Config.ReturnImmediately || r.Config.PushConfig != nil) {
		return nil, a2a.ErrUnsupportedOperation
	}
	// The SDK detaches cancellation before invoking an executor. Keep the actual
	// inbound context explicitly so CF and downstream see the caller's deadline.
	executor := requestExecutor{Executor: h.executor, ctx: ctx}
	return a2asrv.NewHandler(executor).SendMessage(ctx, r)
}

type requestExecutor struct {
	*Executor
	ctx context.Context
}

func (e requestExecutor) Execute(_ context.Context, x *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return e.Executor.Execute(e.ctx, x)
}
func (*oneShotHandler) SendStreamingMessage(context.Context, *a2a.SendMessageRequest) iter.Seq2[a2a.Event, error] {
	return unsupportedStream()
}
func (*oneShotHandler) SubscribeToTask(context.Context, *a2a.SubscribeToTaskRequest) iter.Seq2[a2a.Event, error] {
	return unsupportedStream()
}
func (*oneShotHandler) CancelTask(context.Context, *a2a.CancelTaskRequest) (*a2a.Task, error) {
	return nil, a2a.ErrTaskNotCancelable
}
func unsupportedStream() iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) { yield(nil, a2a.ErrUnsupportedOperation) }
}
