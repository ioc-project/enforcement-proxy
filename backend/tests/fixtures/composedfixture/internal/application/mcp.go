// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package application

// These endpoints belong only to the disposable integration protocol fixture.
// They independently record actual CF references and executed MCP tool effects.
import (
	"encoding/json"
	"io"
	"maps"
	"net/http"

	cfpb "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type controlledVerdict struct {
	TraceID     string `json:"trace_id"`
	MASID       string `json:"mas_id"`
	Source      string `json:"source_agent_id"`
	Destination string `json:"destination_agent_id"`
	Action      string `json:"action"`
}
type referenceObservation struct {
	TraceID     string            `json:"trace_id"`
	MASID       string            `json:"mas_id"`
	Source      string            `json:"source_agent_id"`
	Destination string            `json:"destination_agent_id"`
	Extra       map[string]string `json:"extra"`
}

func (f *fixture) controlledDisposition(in *cfpb.GetDispositionRequest) (*cfpb.GetDispositionResponse, bool, error) {
	p := in.GetPayload()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, referenceObservation{p.GetTraceId(), p.GetMasId(), p.GetSourceAgentId(), p.GetDestinationAgentId(), maps.Clone(in.GetExtra())})
	expected, ok := f.verdicts[p.GetTraceId()]
	if !ok {
		return nil, false, nil
	}
	if p.GetTraceId() == "" || p.GetSpanId() == "" || p.GetMasId() != expected.MASID || p.GetSourceAgentId() != expected.Source || p.GetDestinationAgentId() != expected.Destination || in.GetExtra()["ioc.adapter"] == "shadi_verifier" && in.GetExtra()["ioc.observe.event_id"] != "event-"+p.GetTraceId() {
		return nil, true, status.Error(codes.InvalidArgument, "controlled canonical references differ")
	}
	f.cf[p.GetDestinationAgentId()]++
	if expected.Action == "unavailable" {
		return nil, true, status.Error(codes.Unavailable, "controlled published-contract outage")
	}
	action := cfpb.GetDispositionResponse_ACTION_ALLOW
	if expected.Action == "block" {
		action = cfpb.GetDispositionResponse_ACTION_BLOCK
	}
	return &cfpb.GetDispositionResponse{Action: action}, true, nil
}
func (f *fixture) registerControls(mux *http.ServeMux) {
	mux.HandleFunc("/test/verdict", func(w http.ResponseWriter, r *http.Request) {
		var verdict controlledVerdict
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
		decoder.DisallowUnknownFields()
		if r.Method != http.MethodPost || decoder.Decode(&verdict) != nil || decoder.Decode(new(any)) != io.EOF || len(verdict.TraceID) != 32 || verdict.MASID == "" || verdict.Source == "" || verdict.Destination == "" || verdict.Action != "allow" && verdict.Action != "block" && verdict.Action != "unavailable" {
			http.Error(w, "invalid controlled test verdict", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.verdicts[verdict.TraceID] = verdict
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"registered":true}`)
	})
	mux.HandleFunc("/requests", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(f.requests)
	})
}
func (f *fixture) registerMCP(mux *http.ServeMux) {
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var request struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&request) != nil || request.JSONRPC != "2.0" {
			http.Error(w, "invalid MCP request", 400)
			return
		}
		if request.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch request.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "counted-integration-tools", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "calculate", "description": "Count and echo a disposable test tool effect", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"message": map[string]string{"type": "string"}}}}}}
		case "tools/call":
			if request.Params.Name != "calculate" {
				http.Error(w, "unknown test tool", 400)
				return
			}
			f.mu.Lock()
			f.upstream["/mcp/tools/call"]++
			f.mu.Unlock()
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": request.Params.Arguments["message"]}}}
		default:
			http.Error(w, "unknown MCP method", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	})
}
