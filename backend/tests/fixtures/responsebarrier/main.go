// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// responsebarrier is a test-only CF/Collector/upstream with an explicit response
// decision barrier. It is not an implementation or qualification of CFN/SCOPE.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"

	cf "github.com/ioc-project/cognition-fabric/api/enforcement/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type hold struct {
	Ready        bool   `json:"ready"`
	Action       string `json:"action"`
	Protocol     string `json:"protocol"`
	Released     bool   `json:"released"`
	Pending      bool   `json:"pending"`
	Canceled     bool   `json:"canceled"`
	Completed    bool   `json:"completed"`
	RequestSpan  string `json:"request_span"`
	ResponseSpan string `json:"response_span"`
	done         chan struct{}
	ctx          context.Context
}

type fixture struct {
	cf.UnimplementedEnforcementServer
	mu    sync.Mutex
	holds map[string]*hold
}

func (f *fixture) GetDisposition(ctx context.Context, r *cf.GetDispositionRequest) (*cf.GetDispositionResponse, error) {
	p := r.GetPayload()
	f.mu.Lock()
	h := f.holds[p.GetTraceId()]
	if h == nil || p.GetMasId() != "response-test" {
		f.mu.Unlock()
		return nil, status.Error(codes.InvalidArgument, "unarmed activity")
	}
	protocol, destination, phase := cf.InteractionProtocol_INTERACTION_PROTOCOL_A2A, "worker", "a2a_response"
	if h.Protocol == "mcp" {
		protocol, destination, phase = cf.InteractionProtocol_INTERACTION_PROTOCOL_MCP, "mcp-server", ""
	}
	if p.GetProtocol() != protocol || p.GetSourceAgentId() != "caller" || p.GetDestinationId() != destination || p.GetDestinationAgentId() != p.GetDestinationId() {
		f.mu.Unlock()
		return nil, status.Error(codes.InvalidArgument, "unexpected protocol or endpoints")
	}
	if p.GetDirection() == cf.Direction_DIRECTION_REQUEST {
		h.RequestSpan = p.GetSpanId()
		f.mu.Unlock()
		return &cf.GetDispositionResponse{Action: cf.GetDispositionResponse_ACTION_ALLOW}, nil
	}
	if p.GetDirection() != cf.Direction_DIRECTION_RESPONSE || h.RequestSpan == "" || p.GetSpanId() != h.RequestSpan || r.Extra["ioc.enforcement.phase"] != phase || r.Extra["ioc.observe.message_id"] != p.GetTraceId() || r.Extra["ioc.observe.event_id"] != "sent-"+p.GetTraceId() {
		f.mu.Unlock()
		return nil, status.Error(codes.InvalidArgument, "response did not retain SDK references, and response direction")
	}
	h.Ready, h.Pending, h.ResponseSpan, h.ctx = true, true, p.GetSpanId(), ctx
	action, done := h.Action, h.done
	f.mu.Unlock()
	select {
	case <-ctx.Done():
		f.mu.Lock()
		h.Pending, h.Canceled = false, true
		f.mu.Unlock()
		return nil, ctx.Err()
	case <-done:
	}
	f.mu.Lock()
	h.Pending = false
	if ctx.Err() != nil {
		h.Canceled = true
		f.mu.Unlock()
		return nil, ctx.Err()
	}
	h.Completed = true
	f.mu.Unlock()
	result := cf.GetDispositionResponse_ACTION_ALLOW
	if action == "block" {
		result = cf.GetDispositionResponse_ACTION_BLOCK
	}
	return &cf.GetDispositionResponse{Action: result}, nil
}

func (f *fixture) AppendAuditRecord(_ context.Context, r *cf.AppendAuditRecordRequest) (*cf.AppendAuditRecordResponse, error) {
	return &cf.AppendAuditRecordResponse{AuditRecordId: r.GetRecord().GetAuditRecordId()}, nil
}

func (f *fixture) control(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	trace := r.URL.Query().Get("trace")
	if r.URL.Path == "/arm" {
		action := r.URL.Query().Get("action")
		if len(trace) != 32 || (action != "allow" && action != "block" && action != "timeout") || f.holds[trace] != nil {
			http.Error(w, "invalid or reused activity", 400)
			return
		}
		protocol := r.URL.Query().Get("protocol")
		if protocol != "a2a" && protocol != "mcp" {
			http.Error(w, "invalid protocol", 400)
			return
		}
		f.holds[trace] = &hold{Action: action, Protocol: protocol, done: make(chan struct{})}
		w.WriteHeader(204)
		return
	}
	h := f.holds[trace]
	if h == nil {
		http.Error(w, "unknown activity", 404)
		return
	}
	if r.URL.Path == "/release" {
		if !h.Pending || h.Released || h.ctx.Err() != nil {
			http.Error(w, "decision not pending", 409)
			return
		}
		h.Released = true
		close(h.done)
		w.WriteHeader(204)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(h)
}

func upstream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Upstream-Secret", "header-secret")
	if r.URL.Path == "/early" || r.URL.Path == "/mcp-early" {
		w.Header().Set("X-Early-Secret", "early-secret")
		w.WriteHeader(http.StatusEarlyHints)
		w.Header().Del("X-Early-Secret")
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/mcp-data" || r.URL.Path == "/mcp-early" {
		var call struct {
			ID string `json:"id"`
		}
		if json.NewDecoder(r.Body).Decode(&call) != nil || call.ID == "" {
			http.Error(w, "invalid MCP fixture request", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": call.ID,
			"result": map[string]any{"content": []map[string]string{{"type": "text", "text": "body-secret"}}},
		})
		return
	}
	_, _ = fmt.Fprint(w, `{"result":"body-secret"}`)
}

func main() {
	f := &fixture{holds: map[string]*hold{}}
	listener, err := net.Listen("tcp", ":9003")
	if err != nil {
		log.Fatal(err)
	}
	server := grpc.NewServer()
	cf.RegisterEnforcementServer(server, f)
	go func() { log.Fatal(server.Serve(listener)) }()
	mux := http.NewServeMux()
	for _, path := range []string{"/arm", "/state", "/release"} {
		mux.HandleFunc(path, f.control)
	}
	for _, path := range []string{"/v1/traces", "/v1/logs"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Type", "application/x-protobuf") })
	}
	mux.HandleFunc("/data", upstream)
	mux.HandleFunc("/early", upstream)
	mux.HandleFunc("/mcp-data", upstream)
	mux.HandleFunc("/mcp-early", upstream)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	log.Fatal(http.ListenAndServe(":8080", mux))
}
