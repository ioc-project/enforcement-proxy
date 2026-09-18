package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

func TestOutcomeFromResult(t *testing.T) {
	tests := []struct {
		name   string
		result a2a.SendMessageResult
		want   string
	}{
		{name: "completed task", result: &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}}, want: "ALLOWED"},
		{name: "failed task", result: &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateFailed}}, want: "BLOCKED"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := outcomeFromResult(tt.result); got != tt.want {
				t.Fatalf("outcomeFromResult() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestContainmentHandlerReportsDeniedEgress(t *testing.T) {
	handler := containmentHandler("example.com:443", func(context.Context, string) error {
		return errors.New("connect: permission denied")
	})
	request := httptest.NewRequest(http.MethodGet, "/demo/egress", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	var got containmentResult
	if err := json.NewDecoder(response.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || !got.Contained || got.Target != "example.com:443" {
		t.Fatalf("status=%d result=%#v", response.Code, got)
	}
}

func TestContainmentHandlerFailsWhenEgressSucceeds(t *testing.T) {
	handler := containmentHandler("example.com:443", func(context.Context, string) error { return nil })
	request := httptest.NewRequest(http.MethodGet, "/demo/egress", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	var got containmentResult
	if err := json.NewDecoder(response.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusInternalServerError || got.Contained {
		t.Fatalf("status=%d result=%#v", response.Code, got)
	}
}

func TestContainmentRoleDoesNotRequireSLIM(t *testing.T) {
	if roleUsesSLIM("containment") {
		t.Fatal("containment runner must start without a SLIM connection")
	}
	for _, role := range []string{"remediation", "financial-responder", "triage-ui"} {
		if !roleUsesSLIM(role) {
			t.Fatalf("roleUsesSLIM(%q) = false", role)
		}
	}
}

func TestShadiEgressArgumentsUseStrictNetworkBlock(t *testing.T) {
	arguments := shadiEgressArguments("example.com:443")
	joined := strings.Join(arguments, " ")
	for _, expected := range []string{"--profile strict", "--net-block", "example.com:443"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("arguments %q do not contain %q", joined, expected)
		}
	}
}

func TestOutcomeFromFailedResultPreservesEnforcementReason(t *testing.T) {
	message := a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("enforcement unavailable"))
	result := &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateFailed, Message: message}}

	outcome, reason := outcomeAndReason(result)
	if outcome != "DEGRADED" || reason != "enforcement unavailable" {
		t.Fatalf("outcome=%q reason=%q", outcome, reason)
	}
}

func TestOutcomeFromBlockedResultPreservesStructuredDenial(t *testing.T) {
	message := a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("blocked by enforcement"))
	result := &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateFailed, Message: message}}

	outcome, reason := outcomeAndReason(result)
	if outcome != "BLOCKED" || reason != "blocked by enforcement" {
		t.Fatalf("outcome=%q reason=%q", outcome, reason)
	}
}
