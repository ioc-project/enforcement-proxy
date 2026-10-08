package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
)

func TestCallerDoesNotMislabelUpstreamFailuresAsPolicyBlocks(t *testing.T) {
	for _, tc := range []struct {
		reason, outcome string
		status          int
	}{
		{"blocked by enforcement", "BLOCKED", 403},
		{"enforcement unavailable", "DEGRADED", 503},
		{"upstream task did not complete", "UPSTREAM_ERROR", 502},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			handler := callerHandler(func(ctx context.Context, request *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
				if messageText(request.Message) != "Plan Porto" || request.Message.Metadata["noa_thread_id"] != "thread-7" || request.Config.ReturnImmediately {
					t.Errorf("bad forwarding: %+v", request)
				}
				return &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateFailed, Message: a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(tc.reason))}}, nil
			})
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest("POST", "/api/ask", strings.NewReader(`{"question":"Plan Porto","thread_id":"thread-7"}`)))
			if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.outcome) {
				t.Fatalf("%d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestCallerRejectsInvalidInputBeforeTransport(t *testing.T) {
	handler := callerHandler(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		t.Error("invalid request forwarded")
		return nil, errors.New("unexpected call")
	})
	for _, body := range []string{`{}`, `{"question":"Plan Porto","route":"arbitrary-destination"}`, `{"question":"Plan Porto","route":"allowed"} {}`, `{"question":"Plan Porto","route":"allowed","url":"http://other"}`, strings.Repeat("x", 17000)} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/ask", strings.NewReader(body)))
		if response.Code != 400 {
			t.Fatalf("got %d for %.80s", response.Code, body)
		}
	}
}

func TestCallerReportsTransportFailure(t *testing.T) {
	handler := callerHandler(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		return nil, errors.New("offline")
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("POST", "/api/ask", strings.NewReader(`{"question":"Plan Porto"}`)))
	if response.Code != 503 || !strings.Contains(response.Body.String(), "TRANSPORT_ERROR") {
		t.Fatalf("%d %s", response.Code, response.Body.String())
	}
}

func TestCallerPreservesExecutionFailure(t *testing.T) {
	handler := callerHandler(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		return nil, &hostipc.DispatchError{Code: "upstream_error"}
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("POST", "/api/ask", strings.NewReader(`{"question":"Plan Porto"}`)))
	if response.Code != 502 || !strings.Contains(response.Body.String(), "UPSTREAM_ERROR") {
		t.Fatalf("%d %s", response.Code, response.Body.String())
	}
}
