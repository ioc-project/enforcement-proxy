// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package response_test

import (
	"context"
	"testing"
	"time"

	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

const mcpToolRequest = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup","_meta":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01","session.id":"session-1"}}}`
const mcpToolResult = `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"answer"}]}}`

func TestMCPResponseGate(t *testing.T) {
	for _, tc := range []struct {
		name, mediaType, body string
		action                req.Action
		code                  int
		enabled, evaluates    bool
	}{
		{"allow", "application/json", mcpToolResult, req.ActionAllow, 0, true, true},
		{"block", "application/json", mcpToolResult, req.ActionBlock, 403, true, true},
		{"timeout", "application/json", mcpToolResult, req.ActionUnspecified, 403, true, true},
		{"SSE", "text/event-stream", "", req.ActionUnspecified, 415, true, false},
		{"wrong id", "application/json", `{"jsonrpc":"2.0","id":2,"result":{}}`, req.ActionUnspecified, 502, true, false},
		{"disabled", "application/json", mcpToolResult, req.ActionUnspecified, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cb := responseCallbacks{support.Callbacks{Result: make(chan int, 1)}, make(chan int, 1)}
			audit := &support.Store{}
			calls := make(chan cf.Request, 2)
			release := make(chan struct{})
			client := support.FinalCF(func(ctx context.Context, r cf.Request) (req.Action, error) {
				calls <- r
				if r.Direction == req.DirectionRequest {
					return req.ActionAllow, nil
				}
				if tc.action == req.ActionUnspecified {
					<-ctx.Done()
					return req.ActionUnspecified, ctx.Err()
				}
				select {
				case <-release:
					return tc.action, nil
				case <-ctx.Done():
					return req.ActionUnspecified, ctx.Err()
				}
			})
			routes := support.RouteConfig()
			route := &routes.Routes[0]
			route.Protocol = "mcp"
			route.ActivityContext = "mcp_observe"
			route.JSONRPCMethods = []string{"tools/call"}
			hold := time.Second
			if tc.name == "timeout" {
				hold = 150 * time.Millisecond
			}
			f := support.NewHTTPFilter(envoy.Config{
				MCPResponseEnabled: tc.enabled,
				ResponsePolicy:     policy(hold, 1),
				Routes:             routes,
				MaxBodyBytes:       1024,
				Mediation:          mediation.Service{CF: client, Store: audit, FailurePosture: mediation.FailOpen},
			}, cb)
			defer f.OnDestroy()
			f.DecodeHeaders(support.Headers{":path": route.Path, ":method": "POST", "traceparent": "00-0123456789abcdef0123456789abcdef-1111111111111111-01"}, false)
			f.DecodeData([]byte(mcpToolRequest), true)
			if got := receive(t, cb.Result); got != 0 {
				t.Fatalf("request callback = %d", got)
			}
			request := receive(t, calls)
			if request.Protocol != "mcp" || request.Direction != req.DirectionRequest {
				t.Fatalf("request did not use MCP + REQUEST: %+v", request)
			}
			headers := f.EncodeHeaders(support.Headers{"content-type": tc.mediaType}, false)
			if !tc.enabled {
				if headers != envoy.Continue {
					t.Fatalf("disabled response gate returned %v", headers)
				}
				return
			}
			if tc.body != "" {
				if headers != envoy.StopAndBufferWatermark {
					t.Fatalf("response headers were not held: %v", headers)
				}
				split := len(tc.body) / 2
				if got := f.EncodeData(responseFrame(tc.body[:split]), false); got != envoy.StopAndBufferWatermark {
					t.Fatalf("partial body was not held: %v", got)
				}
				f.CompleteUpstreamResponse()
				if got := f.EncodeData(responseFrame(tc.body[split:]), true); got != envoy.Running {
					t.Fatalf("complete response returned %v", got)
				}
			} else if headers != envoy.Running {
				t.Fatalf("unsupported headers returned %v", headers)
			}
			if tc.evaluates {
				response := receive(t, calls)
				if response.Protocol != "mcp" || response.Direction != req.DirectionResponse ||
					response.MASID != request.MASID || response.SourceAgentID != request.SourceAgentID ||
					response.DestinationAgentID != request.DestinationAgentID || response.TraceID != request.TraceID ||
					response.SpanID != request.SpanID || response.Extra[cf.KeyObserveSessionID] != "session-1" ||
					response.Extra[cf.KeyItemKind] != cf.ItemKindToolCall || response.Extra[cf.KeyEnforcementPhase] != "" {
					t.Fatalf("wrong MCP response disposition request: %+v", response)
				}
				if _, err := cf.ValidateExtra(response.Extra); err != nil {
					t.Fatal(err)
				}
				if tc.action != req.ActionUnspecified {
					select {
					case result := <-cb.response:
						t.Fatalf("response callback before CF decision: %d", result)
					default:
					}
					close(release)
				}
			}
			if result := receive(t, cb.response); result != tc.code {
				t.Fatalf("response callback = %d, want %d", result, tc.code)
			}
			select {
			case extra := <-calls:
				t.Fatalf("unexpected CF call: %+v", extra)
			default:
			}
			if tc.body != "" {
				audit.Mu.Lock()
				defer audit.Mu.Unlock()
				if len(audit.Records) != 2 {
					t.Fatalf("want request and delivery audits, got %d", len(audit.Records))
				}
				delivery := audit.Records[1]
				if delivery.Direction == nil || *delivery.Direction != req.DirectionResponse ||
					delivery.BoundaryEvidence["request_audit_record_id"] != audit.Records[0].ID ||
					delivery.BoundaryEvidence["request_upstream_invocation"] != "completed" {
					t.Fatalf("invalid linked response audit: %+v", delivery)
				}
				if _, err := cf.AuditRequest(delivery); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("timed out awaiting test callback")
		var zero T
		return zero
	}
}
