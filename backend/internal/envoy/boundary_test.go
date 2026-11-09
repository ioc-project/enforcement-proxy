// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestBoundaryJSONRPCSelectionPassesControlWithoutCFAndMediatesWork(t *testing.T) {
	for _, tc := range []struct {
		name, method, body string
		work               bool
	}{
		{"A2A polling", "POST", `{"jsonrpc":"2.0","method":"GetTask","params":{"id":"task"}}`, false},
		{"MCP initialization", "POST", `{"jsonrpc":"2.0","method":"initialize","params":{}}`, false},
		{"MCP event stream", "GET", "", false},
		{"A2A work", "POST", `{"jsonrpc":"2.0","method":"SendMessage","params":{}}`, true},
		{"MCP work", "POST", `{"jsonrpc":"2.0","method":"tools/call","params":{}}`, true},
		{"A2A case shadow after method", "POST", `{"jsonrpc":"2.0","method":"SendMessage","METHOD":"GetTask","params":{}}`, true},
		{"A2A case shadow before method", "POST", `{"jsonrpc":"2.0","METHOD":"GetTask","method":"SendMessage","params":{}}`, true},
		{"MCP case shadow after method", "POST", `{"jsonrpc":"2.0","method":"tools/call","METHOD":"initialize","params":{}}`, true},
		{"MCP case shadow before method", "POST", `{"jsonrpc":"2.0","METHOD":"initialize","method":"tools/call","params":{}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := publication{calls: make(chan activity.Snapshot, 1)}
			f, cb, client := boundaryFilter(t, p, 200)
			raw, _ := json.Marshal(f.cfg.Routes.Routes[0])
			var route map[string]interface{}
			_ = json.Unmarshal(raw, &route)
			route["jsonrpc_methods"] = []string{"SendMessage", "tools/call"}
			raw, _ = json.Marshal(route)
			_ = json.Unmarshal(raw, &f.cfg.Routes.Routes[0])
			status := f.DecodeHeaders(headers{":path": "/v1/chat", ":method": tc.method, "content-type": "application/json"}, tc.body == "")
			if tc.body != "" {
				status = f.DecodeData([]byte(tc.body), true)
			}
			if !tc.work {
				if status != Continue {
					t.Fatalf("control traffic blocked: status=%v", status)
				}
				f.OnStreamComplete()
				if len(p.calls) != 0 || len(client.requests) != 0 {
					t.Fatal("control traffic published/submitted to CF")
				}
				return
			}
			if status != Running {
				t.Fatalf("work bypassed mediation: %v", status)
			}
			select {
			case <-cb.result:
			case <-time.After(time.Second):
				t.Fatal("work not mediated")
			}
			if len(p.calls) != 1 || len(client.requests) != 1 {
				t.Fatal("work publication/CF missing")
			}
		})
	}
}

type publication struct {
	calls   chan activity.Snapshot
	release chan struct{}
}

func (p publication) Publish(ctx context.Context, s activity.Snapshot, parent string) (activity.Reference, error) {
	p.calls <- s
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return activity.Reference{}, ctx.Err()
		}
	}
	return activity.Reference{TraceID: "0123456789abcdef0123456789abcdef", SpanID: "3333333333333333"}, nil
}
func boundaryFilter(t *testing.T, p activity.Publisher, limit int) (*HTTPFilter, callbacks, captureCF) {
	t.Helper()
	b, err := mediation.NewBoundary(p, 200*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond, 1)
	if err != nil {
		t.Fatal(err)
	}
	routes := routeConfig()
	routes.Routes[0].ActivityProfile = "boundary"
	cb := callbacks{result: make(chan int, 2)}
	client := captureCF{requests: make(chan cf.Request, 2)}
	f := newTestHTTPFilter(Config{Routes: routes, Mediation: mediation.Service{CF: client, Store: &store{}, FailurePosture: mediation.FailOpen}, MaxBodyBytes: limit, Boundary: b}, cb)
	t.Cleanup(f.OnDestroy)
	return f, cb, client
}
func TestBoundaryHTTPWaitsForFullPublication(t *testing.T) {
	p := publication{calls: make(chan activity.Snapshot, 1), release: make(chan struct{})}
	f, cb, client := boundaryFilter(t, p, 100)
	f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", ":authority": "peer", "content-type": "application/json"}, false)
	f.DecodeData([]byte(`{"ask":`), false)
	if len(p.calls) != 0 || len(client.requests) != 0 {
		t.Fatal("published incomplete request")
	}
	f.DecodeData([]byte(`"hello"}`), true)
	snapshot := <-p.calls
	if string(snapshot.Body) != `{"ask":"hello"}` || len(client.requests) != 0 {
		t.Fatalf("invalid snapshot or premature CF: %s", snapshot.Body)
	}
	close(p.release)
	if <-cb.result != 0 {
		t.Fatal("allow not forwarded")
	}
	if r := <-client.requests; r.SpanID != "3333333333333333" {
		t.Fatalf("transport reference used: %+v", r)
	}
}

func TestBoundaryRejectsApplicationActivityBeforePublication(t *testing.T) {
	for _, body := range []string{
		`{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}`,
		`{"message":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`,
		`{"params":{"metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}}`,
		`{"params":{"_meta":{"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"}}}`,
		`{"message":{"metadata":{"observe":{"traceparent":null}}}}`,
	} {
		t.Run(body, func(t *testing.T) {
			p := publication{calls: make(chan activity.Snapshot, 1)}
			f, cb, client := boundaryFilter(t, p, 1024)
			f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json"}, false)
			f.DecodeData([]byte(body), true)
			select {
			case code := <-cb.result:
				if code != 400 {
					t.Fatalf("conflicting activity was not rejected: %d", code)
				}
			case <-time.After(time.Second):
				t.Fatal("no rejection for application activity")
			}
			if len(p.calls) != 0 || len(client.requests) != 0 {
				t.Fatal("conflicting activity published or submitted to CF")
			}
		})
	}
}
func TestBoundaryOversizeNeverFailsOpen(t *testing.T) {
	p := publication{calls: make(chan activity.Snapshot, 1)}
	f, cb, client := boundaryFilter(t, p, 3)
	f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json"}, false)
	f.DecodeData([]byte(`{"ask":"hello"}`), true)
	if <-cb.result != 413 || len(p.calls) != 0 || len(client.requests) != 0 {
		t.Fatal("oversized request published or forwarded")
	}
}
func TestBoundaryBodyAcquisitionUsesHoldBudget(t *testing.T) {
	p := publication{calls: make(chan activity.Snapshot, 1)}
	f, cb, client := boundaryFilter(t, p, 100)
	f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json"}, false)
	select {
	case code := <-cb.result:
		if code != 408 {
			t.Fatalf("timeout status %d", code)
		}
	case <-time.After(time.Second):
		t.Fatal("body acquisition did not expire")
	}
	f.DecodeData([]byte(`{}`), true)
	if len(p.calls) != 0 || len(client.requests) != 0 {
		t.Fatal("late body resumed timed-out mediation")
	}
}

func TestBoundaryInvalidContextRetainsAuditableRejection(t *testing.T) {
	p := publication{calls: make(chan activity.Snapshot, 1)}
	f, cb, client := boundaryFilter(t, p, 100)
	h := headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json", "traceparent": "invalid"}
	f.DecodeHeaders(h, false)
	if <-cb.result != 400 || f.decision.Record.TraceID == "" || f.decision.Record.SpanID != "" || h["traceparent"] != "invalid" || len(p.calls) != 0 || len(client.requests) != 0 {
		t.Fatalf("unauditable or fabricated rejection: %+v", f.decision.Record)
	}
}

func TestBoundaryDoesNotExtendMainDecisionDeadline(t *testing.T) {
	f, _, _ := boundaryFilter(t, publication{calls: make(chan activity.Snapshot, 1)}, 100)
	f.cfg.DecisionTimeout = 20 * time.Millisecond
	limit := time.Now().Add(f.cfg.DecisionTimeout)
	f.DecodeHeaders(headers{":path": "/v1/chat", ":method": "POST", "content-type": "application/json"}, false)
	deadline, ok := f.mediationCtx.Deadline()
	if !ok || deadline.After(limit.Add(5*time.Millisecond)) {
		t.Fatal("boundary extended the decision deadline from main")
	}
}
