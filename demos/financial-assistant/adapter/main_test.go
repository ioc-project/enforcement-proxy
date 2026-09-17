package main

import (
	"context"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

type capturingSender struct{ request *a2a.SendMessageRequest }

func (s *capturingSender) SendMessage(_ context.Context, request *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	s.request = request
	return &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateFailed}}, nil
}

func TestForwarderSelectsRestrictedBridge(t *testing.T) {
	s := &capturingSender{}
	normal := &capturingSender{}
	f := forwarder{sender: normal, restrictedSender: s, destination: "financial-advisor"}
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
	if normal.request != nil {
		t.Fatal("restricted operation reached normal bridge")
	}
	if _, ok := s.request.Message.Metadata["demo.policy_target"]; ok {
		t.Fatal("caller must not select CF policy identity through metadata")
	}
}

func TestDemoDestinationForPrompt(t *testing.T) {
	tests := []struct {
		name   string
		prompt string
		want   string
	}{
		{
			name:   "loan assessment remains with the financial advisor",
			prompt: "Assess APP-7741 for a 25000 USD auto loan.",
			want:   "financial-advisor",
		},
		{
			name:   "new beneficiary transfer is sent to the Fake CE block destination",
			prompt: "Transfer $12,000 to a new beneficiary.",
			want:   "beneficiary-agent",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := demoDestinationForPrompt(tt.prompt, "financial-advisor"); got != tt.want {
				t.Fatalf("demoDestinationForPrompt() = %q, want %q", got, tt.want)
			}
		})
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

func TestForwarderNormalRouteIgnoresPolicyMetadata(t *testing.T) {
	normal, restricted := &capturingSender{}, &capturingSender{}
	f := forwarder{sender: normal, restrictedSender: restricted, destination: "financial-advisor"}
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Assess a loan"))
	message.Metadata = map[string]any{"demo.policy_target": "beneficiary-agent"}
	for _, err := range f.Execute(context.Background(), &a2asrv.ExecutorContext{Message: message}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if normal.request == nil || restricted.request != nil {
		t.Fatal("caller metadata changed configured route selection")
	}
}
