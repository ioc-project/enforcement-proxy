package agentbridge

import (
	"context"
	"errors"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"testing"
	"time"
)

func TestHandlerDoesNotRetainCompletedTasks(t *testing.T) {
	s := &memoryStore{}
	h := NewHandler(executor(s))
	result, err := h.SendMessage(context.Background(), &a2a.SendMessageRequest{Message: execution().Message})
	if err != nil {
		t.Fatal(err)
	}
	task, ok := result.(*a2a.Task)
	if !ok || task.Status.State != a2a.TaskStateCompleted {
		t.Fatalf("result=%+v", result)
	}
	if _, err := h.GetTask(context.Background(), &a2a.GetTaskRequest{ID: task.ID}); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Fatalf("task retained: %v", err)
	}
}
func TestHandlerRejectsNonOneShotCalls(t *testing.T) {
	s := &memoryStore{}
	e := executor(s)
	h := NewHandler(e)
	r := &a2a.SendMessageRequest{Message: execution().Message, Config: &a2a.SendMessageConfig{ReturnImmediately: true}}
	if _, err := h.SendMessage(context.Background(), r); !errors.Is(err, a2a.ErrUnsupportedOperation) {
		t.Fatalf("accepted async: %v", err)
	}
	r.Config = nil
	r.Message.TaskID = "previous-task"
	if _, err := h.SendMessage(context.Background(), r); !errors.Is(err, a2a.ErrUnsupportedOperation) {
		t.Fatalf("accepted continuation: %v", err)
	}
	for _, err := range h.SendStreamingMessage(context.Background(), r) {
		if !errors.Is(err, a2a.ErrUnsupportedOperation) {
			t.Fatalf("stream err=%v", err)
		}
	}
	if len(s.records) != 0 {
		t.Fatal("unsupported request mediated")
	}
}

func TestHandlerPropagatesCallerCancellationToDownstream(t *testing.T) {
	s := &memoryStore{}
	e := executor(s)
	e.Timeout = 10 * time.Second
	entered := make(chan struct{})
	stopped := make(chan struct{})
	e.Sender = senderFunc(func(c context.Context, _ *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		close(entered)
		<-c.Done()
		close(stopped)
		return nil, c.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = NewHandler(e).SendMessage(ctx, &a2a.SendMessageRequest{Message: execution().Message})
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("downstream did not start")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("SDK detached caller cancellation")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("caller did not return")
	}
}
