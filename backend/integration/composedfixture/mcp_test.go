// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
)

func TestMCPFixtureCountsOnlyExecutedToolsAndReturnsNativeProtocol(t *testing.T) {
	f := newFixture()
	for _, method := range []string{"initialize", "notifications/initialized", "tools/list", "tools/call"} {
		body := `{"jsonrpc":"2.0","id":2,"method":"` + method + `","params":{"name":"calculate","arguments":{"message":"effect-proof"}}}`
		if method == "notifications/initialized" {
			body = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
		}
		recorder := httptest.NewRecorder()
		f.handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body)))
		if method == "notifications/initialized" {
			if recorder.Code != http.StatusAccepted {
				t.Fatal("notification not acknowledged")
			}
			continue
		}
		var response map[string]any
		if json.Unmarshal(recorder.Body.Bytes(), &response) != nil || response["result"] == nil {
			t.Fatal("native MCP result missing")
		}
	}
	if f.upstream["/mcp/tools/call"] != 1 {
		t.Fatal("control/discovery was counted as application execution")
	}
}
func TestControlledCFVerdictBindsExactOwnerIdentityEnvelope(t *testing.T) {
	f := newFixture()
	body := `{"trace_id":"0123456789abcdef0123456789abcdef","mas_id":"unrelated-mas","source_agent_id":"opaque-caller","destination_agent_id":"opaque-tools","action":"block"}`
	recorder := httptest.NewRecorder()
	f.handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/test/verdict", strings.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatal("controlled test verdict not registered")
	}
	request := &cfpb.GetDispositionRequest{Payload: &cfpb.GetDispositionPayload{MasId: "unrelated-mas", SourceAgentId: "opaque-caller", DestinationAgentId: "opaque-tools", TraceId: "0123456789abcdef0123456789abcdef", SpanId: "0123456789abcdef"}}
	reply, err := f.GetDisposition(context.Background(), request)
	if err != nil || reply.GetAction() != cfpb.GetDispositionResponse_ACTION_BLOCK {
		t.Fatal("exact controlled MCP envelope not evaluated")
	}
	request.Payload.DestinationAgentId = "wrong-tools"
	if _, err = f.GetDisposition(context.Background(), request); err == nil {
		t.Fatal("identity mismatch accepted by protocol fixture")
	}
}
