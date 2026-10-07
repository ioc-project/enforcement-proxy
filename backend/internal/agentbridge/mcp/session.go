package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// Peer is one native SLIM session, owned exclusively by one ingress session.
// Exchange must honor cancellation and must not retry a potentially executed call.
type Peer interface {
	Exchange(context.Context, []byte, bool) ([]byte, error)
}

// Session implements the synchronous tools-only MCP profile. Lifecycle and
// discovery bypass CF; only tools/call is a mediated item. Requests and successful
// upstream replies are forwarded byte-for-byte. A non-nil Handle error requires
// transport teardown after sending any returned error response.
type Session struct {
	Mediation    mediation.Service
	Peer         Peer
	Route        agentbridge.Route
	SessionID    string
	Correlate    func(context.Context) (context.Context, string, error)
	MaxBodyBytes int
	Timeout      time.Duration
	mu           sync.Mutex
	phase        int // 0: new, 1: initialize succeeded, 2: initialized
}

func (s *Session) Validate() error {
	if err := s.Route.Validate(); err != nil {
		return err
	}
	if s.Peer == nil || s.Mediation.CF == nil || s.Mediation.Store == nil || s.SessionID == "" || s.Correlate == nil || s.MaxBodyBytes <= 0 || s.Timeout <= 0 {
		return fmt.Errorf("agentbridge: MCP peer, core, session, correlation and positive limits required")
	}
	return nil
}

func (s *Session) Handle(parent context.Context, body []byte) (response []byte, handleErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, s.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(body) > s.MaxBodyBytes {
		return mcpError(nil, -32600, "request exceeds configured body limit"), errors.New("MCP request too large")
	}
	if !json.Valid(body) || !utf8.Valid(body) {
		return mcpError(nil, -32700, "invalid JSON"), nil
	}
	var message mcpEnvelope
	if err := decodeMCP(body, &message); err != nil || message.JSONRPC != "2.0" || message.Method == "" || message.Result != nil || message.Error != nil {
		return mcpError(nil, -32600, "invalid MCP request"), nil
	}
	notification := message.ID == nil
	defer func() {
		if notification {
			response = nil
		}
	}()
	if !notification && !validMCPID(message.ID) {
		return mcpError(nil, -32600, "invalid request ID"), nil
	}
	if notification && message.Method != "notifications/initialized" {
		// JSON-RPC forbids replies to notifications; terminate unsupported flows.
		return nil, fmt.Errorf("unsupported MCP notification")
	}
	fail := func(code int, reason string) ([]byte, error) {
		if notification {
			return nil, errors.New(reason)
		}
		return mcpError(message.ID, code, reason), nil
	}
	params := map[string]json.RawMessage{}
	if message.Params != nil && (json.Unmarshal(message.Params, &params) != nil || params == nil) {
		return fail(-32602, "params must be an object")
	}
	if params["task"] != nil {
		return fail(-32602, "task execution is unsupported")
	}
	if meta, ok := params["_meta"]; ok {
		var fields map[string]json.RawMessage
		if json.Unmarshal(meta, &fields) != nil || fields == nil {
			return fail(-32602, "invalid metadata")
		}
		if fields["progressToken"] != nil {
			return fail(-32602, "progress notifications are unsupported")
		}
	}
	switch message.Method {
	case "initialize":
		if s.phase != 0 {
			return fail(-32600, "session already initialized")
		}
		var version string
		var caps map[string]json.RawMessage
		var info struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}
		if json.Unmarshal(params["protocolVersion"], &version) != nil || version == "" || json.Unmarshal(params["capabilities"], &caps) != nil || caps == nil || len(caps) != 0 || json.Unmarshal(params["clientInfo"], &info) != nil || info.Name == "" || info.Version == "" {
			return fail(-32602, "tools-only profile requires protocolVersion, clientInfo and empty client capabilities")
		}
	case "notifications/initialized":
		if !notification || s.phase != 1 {
			return fail(-32600, "unexpected initialized notification")
		}
	case "ping":
	case "tools/list":
		if s.phase != 2 {
			return fail(-32600, "session is not initialized")
		}
		if cursor, ok := params["cursor"]; ok {
			var text string
			if json.Unmarshal(cursor, &text) != nil {
				return fail(-32602, "invalid cursor")
			}
		}
	case "tools/call":
		if s.phase != 2 {
			return fail(-32600, "session is not initialized")
		}
		var name string
		if json.Unmarshal(params["name"], &name) != nil || name == "" {
			return fail(-32602, "tool name is required")
		}
		if arguments, ok := params["arguments"]; ok {
			var object map[string]json.RawMessage
			if json.Unmarshal(arguments, &object) != nil || object == nil {
				return fail(-32602, "arguments must be an object")
			}
		}
	default:
		return fail(-32601, "MCP method is unsupported")
	}
	ctx, traceID, err := s.Correlate(ctx)
	if err != nil || ctx == nil || traceID == "" {
		return mcpError(message.ID, -32603, "trace correlation unavailable"), errors.New("MCP correlation failed")
	}
	var decision mediation.Decision
	if message.Method == "tools/call" {
		var meta map[string]any
		if params["_meta"] != nil {
			_ = json.Unmarshal(params["_meta"], &meta)
		}
		activityTrace, spanID, referenceErr := mediation.ActivityReference(ctx, meta)
		if referenceErr != nil {
			return mcpError(message.ID, -32602, "activity trace/span reference required"), nil
		}
		metadata := s.Route.Metadata(s.SessionID)
		metadata.Protocol, metadata.Route, metadata.ItemKind = "mcp", "tools/call", "mcp.tool_call"
		metadata.Extra[cf.KeyItemKind] = cf.ItemKindToolCall
		decision, err = s.Mediation.Mediate(ctx, mediation.Input{Metadata: metadata, TraceID: activityTrace, SpanID: spanID, ContentType: "application/json", Body: body})
		defer func() {
			if err := s.Mediation.RecordFinal(context.WithoutCancel(ctx), decision.Record); err != nil {
				slog.Warn("agentbridge: MCP audit enqueue failed", "trace_id", activityTrace, "span_id", spanID, "error", err)
			}
		}()
		if err != nil {
			if errors.Is(err, mediation.ErrInvalidInput) {
				return mcpError(message.ID, -32603, "invalid enforcement input"), nil
			}
			if errors.Is(err, mediation.ErrUnsupportedDisposition) {
				return mcpError(message.ID, -32603, "unsupported enforcement disposition"), nil
			}
			return mcpError(message.ID, -32603, "enforcement unavailable"), nil
		}
		if !decision.Allow {
			return mcpJSON(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"isError": true, "content": []any{map[string]string{"type": "text", "text": "blocked by enforcement"}}}}), nil
		}
	}
	if err := ctx.Err(); err != nil {
		decision.Record.AppliedOutcome = req.OutcomeDegraded
		decision.Record.DegradationReason = "canceled_before_upstream"
		decision.Record.UpstreamInvocation = req.UpstreamNotCalled
		return mcpError(message.ID, -32603, "request canceled before upstream invocation"), err
	}
	response, err = s.Peer.Exchange(ctx, body, !notification)
	if err != nil {
		return mcpError(message.ID, -32603, "upstream request failed"), err
	}
	if notification {
		s.phase = 2
		return nil, nil
	}
	if len(response) > s.MaxBodyBytes {
		return mcpError(message.ID, -32603, "upstream response exceeds configured body limit"), errors.New("MCP response too large")
	}
	var reply mcpEnvelope
	if err := decodeMCP(response, &reply); err != nil || reply.JSONRPC != "2.0" || !sameMCPID(reply.ID, message.ID) || reply.Method != "" || (reply.Result == nil) == (reply.Error == nil) {
		return mcpError(message.ID, -32603, "invalid upstream response"), errors.New("invalid MCP response")
	}
	if !validMCPReply(reply, message.Method) {
		return mcpError(message.ID, -32603, "invalid upstream result"), errors.New("invalid MCP result")
	}
	if message.Method == "initialize" && reply.Result != nil {
		var result struct {
			ProtocolVersion string                     `json:"protocolVersion"`
			Capabilities    map[string]json.RawMessage `json:"capabilities"`
			ServerInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		}
		if json.Unmarshal(reply.Result, &result) != nil || !supportedMCPVersion(result.ProtocolVersion) || result.ServerInfo.Name == "" || result.ServerInfo.Version == "" || !mcpToolCapabilities(result.Capabilities) {
			return mcpError(message.ID, -32603, "upstream does not support the tools-only profile"), errors.New("unsupported MCP capabilities")
		}
		var tools map[string]json.RawMessage
		if json.Unmarshal(result.Capabilities["tools"], &tools) != nil || tools == nil || (tools["listChanged"] != nil && string(tools["listChanged"]) != "false") {
			return mcpError(message.ID, -32603, "tool list notifications are unsupported"), errors.New("unsupported MCP notifications")
		}
		s.phase = 1
	}
	if message.Method == "tools/call" {
		decision.Record.UpstreamInvocation = req.UpstreamCompleted
	}
	return response, nil
}
