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
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
)

func TestDemoDecisionContextArmsOnlyTheBlockAction(t *testing.T) {
	requests := 0
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodPost || r.URL.Path != "/demo/decisions/block" {
			t.Fatalf("fixture request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"traceparent":"00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"}`))
	}))
	defer fixture.Close()

	allow, err := demoDecisionContext(context.Background(), "allow", fixture.Client(), fixture.URL)
	if err != nil {
		t.Fatalf("allow context: %v", err)
	}
	allowMetadata, _ := hostipc.MetadataFromContext(allow)
	if !validTraceparent(allowMetadata["traceparent"]) {
		t.Fatalf("allow traceparent = %q, want valid traceparent", allowMetadata["traceparent"])
	}
	block, err := demoDecisionContext(context.Background(), "block", fixture.Client(), fixture.URL)
	if err != nil {
		t.Fatalf("block context: %v", err)
	}
	metadata, _ := hostipc.MetadataFromContext(block)
	if metadata["traceparent"] != "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01" {
		t.Fatalf("block traceparent = %q", metadata["traceparent"])
	}
	if traceIDFromContext(block) != "0123456789abcdef0123456789abcdef" || spanIDFromContext(block) != "0123456789abcdef" {
		t.Fatal("block activity trace/span pair was not preserved")
	}
	if requests != 1 {
		t.Fatalf("fixture requests = %d, want 1", requests)
	}
}

func TestSpanIDFromContext(t *testing.T) {
	for _, value := range []string{"", "malformed", "00-0123456789abcdef0123456789abcdef-invalid-01"} {
		ctx := hostipc.WithMetadata(context.Background(), map[string]string{"traceparent": value})
		if got := spanIDFromContext(ctx); got != "" {
			t.Fatalf("span for %q = %q", value, got)
		}
	}
	ctx := hostipc.WithMetadata(context.Background(), map[string]string{
		"traceparent": "00-0123456789abcdef0123456789abcdef-1123456789abcdef-01",
	})
	if got := spanIDFromContext(ctx); got != "1123456789abcdef" {
		t.Fatalf("span = %q", got)
	}
}

func validTraceparent(value string) bool {
	parts := strings.Split(value, "-")
	return len(parts) == 4 && parts[0] == "00" && len(parts[1]) == 32 && len(parts[2]) == 16 && parts[3] == "01"
}

func TestDemoDecisionContextFailsClosedWhenFixtureIsUnavailable(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer fixture.Close()
	if _, err := demoDecisionContext(context.Background(), "block", fixture.Client(), fixture.URL); err == nil {
		t.Fatal("block context succeeded while fixture was unavailable")
	}
}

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
		return errKernelDenied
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
	if isApplicationRole("containment") {
		t.Fatal("containment runner must start without a SLIM connection")
	}
	for _, role := range []string{"remediation", "financial-responder", "triage-ui"} {
		if !isApplicationRole(role) {
			t.Fatalf("isApplicationRole(%q) = false", role)
		}
	}
}

func TestShadiEgressArgumentsUsePinnedProbe(t *testing.T) {
	arguments := shadiEgressArguments("example.com:443")
	joined := strings.Join(arguments, " ")
	for _, expected := range []string{"probe", "example.com:443"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("arguments %q do not contain %q", joined, expected)
		}
	}
}

func TestContainmentDoesNotTreatBrokenProbeAsDenial(t *testing.T) {
	handler := containmentHandler("example.com:443", func(context.Context, string) error { return errors.New("executable missing") })
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/demo/egress", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d", response.Code)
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
