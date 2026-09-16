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

func TestForwarderUsesAgentBridgePolicyTargetContract(t *testing.T) {
	s := &capturingSender{}
	f := forwarder{sender: s, destination: "financial-advisor"}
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
	if got := s.request.Message.Metadata["demo.policy_target"]; got != "beneficiary-agent" {
		t.Fatalf("AgentBridge policy target = %v, want beneficiary-agent", got)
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
