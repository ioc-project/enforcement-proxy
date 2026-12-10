// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// ResponsePolicy bounds held response memory independently of request publication.
// One instance is shared by all streams in a loaded configuration.
type ResponsePolicy struct {
	HoldBudget time.Duration
	slots      chan struct{}
}

func NewResponsePolicy(hold time.Duration, concurrent int) (*ResponsePolicy, error) {
	if hold <= 0 || concurrent <= 0 {
		return nil, errors.New("invalid response hold budget or concurrency")
	}
	return &ResponsePolicy{HoldBudget: hold, slots: make(chan struct{}, concurrent)}, nil
}
func (p *ResponsePolicy) Acquire() (func(), bool) {
	select {
	case p.slots <- struct{}{}:
		return func() { <-p.slots }, true
	default:
		return nil, false
	}
}

// Encoder callbacks must never use the decoder continuation or local-reply API.
type ResponseCallbacks interface {
	ContinueResponse()
	SendResponseReply(int, string)
}

// All fields are guarded by the containing filter's callbackMu. Immutable copies
// are handed to the decision goroutine, which rejoins that lock before release.
type responseGate struct {
	admission         runtimegate.Admission
	ctx               context.Context
	cancel            context.CancelFunc
	release           func()
	body              []byte
	observedBytes     int64
	truncated         bool
	contentType       string
	started, terminal bool
	request           req.Record
}

func (f *HTTPFilter) encodeResponseHeaders(h HeaderMap, end bool) Status {
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	f.decisionMu.Lock()
	a2a := f.cfg.ResponseEnabled && f.route.Protocol == "a2a"
	mcp := f.cfg.MCPResponseEnabled && f.route.Protocol == "mcp" && f.route.ItemKind == cf.ItemKindToolCall
	eligible := (a2a || mcp) && f.continued && !f.localReply && !f.streamEnded
	request := f.decision.Record
	f.decisionMu.Unlock()
	if !eligible {
		return Continue
	}
	if f.response != nil {
		if f.response.terminal {
			return Running
		}
		if g := f.response; g.ctx.Err() != nil {
			return f.rejectResponseLocked(504, "response acquisition timed out")
		}
		return StopAndBufferWatermark
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &responseGate{ctx: ctx, cancel: cancel, request: request}
	f.response = g
	var activationErr error
	g.admission, activationErr = runtimegate.Begin(f.cfg.ActivationGate)
	if activationErr != nil {
		return f.rejectResponseLocked(403, "inactive response route")
	}
	if f.cfg.ResponsePolicy == nil || f.cfg.MaxBodyBytes <= 0 {
		return f.rejectResponseLocked(503, "response gate unavailable")
	}
	if _, ok := f.callbacks.(ResponseCallbacks); !ok {
		return f.rejectResponseLocked(503, "encoder callbacks unavailable")
	}
	release, ok := f.cfg.ResponsePolicy.Acquire()
	if !ok {
		return f.rejectResponseLocked(503, "response capacity exhausted")
	}
	g.release = release
	g.cancel()
	g.ctx, g.cancel = context.WithTimeout(context.Background(), f.cfg.ResponsePolicy.HoldBudget)
	if h == nil {
		return f.rejectResponseLocked(415, "missing response headers")
	}
	g.contentType = h.Get("content-type")
	typ, _, err := mime.ParseMediaType(g.contentType)
	if err != nil || (typ != "application/json" && !strings.HasSuffix(typ, "+json")) || h.Get("content-encoding") != "" || h.Get("upgrade") != "" || h.Get("trailer") != "" {
		return f.rejectResponseLocked(415, "unsupported response profile")
	}
	if length := h.Get("content-length"); length != "" {
		n, err := strconv.ParseInt(length, 10, 64)
		if err != nil || n < 0 || n > int64(f.cfg.MaxBodyBytes) {
			g.truncated = true
			return f.rejectResponseLocked(413, "response exceeds limit")
		}
	}
	if end {
		return f.startResponseLocked()
	}
	// Receive every frame to enforce the byte limit before end-of-stream.
	// While waiting, the Go ABI cannot send an asynchronous local reply.
	// Native Envoy timeouts terminate idle/stalled streams; the next encode
	// callback enforces our expired budget before any content can be released.
	return StopAndBufferWatermark
}

func (f *HTTPFilter) encodeResponseData(body ResponseBuffer, end bool) Status {
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	g := f.response
	if g == nil {
		return Continue
	}
	if g.terminal || g.started {
		return Running
	}
	if g.ctx.Err() != nil {
		g.truncated = true
		return f.rejectResponseLocked(504, "response acquisition timed out")
	}
	if body != nil {
		size := body.Len()
		g.observedBytes += int64(size)
		if size > f.cfg.MaxBodyBytes-len(g.body) {
			g.truncated = true
			return f.rejectResponseLocked(413, "response exceeds limit")
		}
		g.body = append(g.body, body.Bytes()...)
	}
	if end {
		return f.startResponseLocked()
	}
	return StopAndBufferWatermark
}

func (f *HTTPFilter) responseInputLocked() mediation.Input {
	g := f.response
	m := f.metadata
	m.Direction = req.DirectionResponse
	// These identify the request's SDK send, not a fabricated completion span.
	// The caller/callee pair stays fixed while the CE evaluates delivery to the caller.
	m.Extra = make(map[string]string)
	for _, key := range []string{cf.KeyObserveSessionID, cf.KeyObserveEventID, cf.KeyObserveMessageID, cf.KeyObserveForkID} {
		if value := g.request.Extra[key]; value != "" {
			m.Extra[key] = value
		}
	}
	if m.Protocol == "a2a" {
		m.Extra[cf.KeyEnforcementPhase] = cf.PhaseA2AResponse
	}
	return mediation.Input{Metadata: m, TraceID: g.request.TraceID, SpanID: g.request.SpanID, ContentType: g.contentType, Body: append([]byte(nil), g.body...), OriginalBodyBytes: g.observedBytes, BodyTruncated: g.truncated}
}

func (f *HTTPFilter) startResponseLocked() Status {
	g := f.response
	result, err := protocolcontext.Object(g.body)
	if err != nil {
		return f.rejectResponseLocked(502, "invalid JSON response")
	}
	if f.route.Protocol == "mcp" && (f.bodyTruncated || !matchesMCPToolResponse(f.body, result)) {
		return f.rejectResponseLocked(502, "invalid MCP tool response")
	}
	if g.ctx.Err() != nil {
		return f.rejectResponseLocked(504, "response deadline exceeded")
	}
	g.started = true
	in := f.responseInputLocked()
	if in.Metadata.Protocol == "a2a" {
		for _, key := range []string{cf.KeyObserveSessionID, cf.KeyObserveEventID, cf.KeyObserveMessageID} {
			if !cf.ValidCorrelationID(in.Metadata.Extra[key]) {
				return f.rejectResponseLocked(403, "missing SDK response correlation")
			}
		}
		if f.route.ActivityContext != "a2a_observe" {
			return f.rejectResponseLocked(403, "response requires SDK request context")
		}
	}
	service := f.cfg.Mediation
	service.FailurePosture = mediation.FailClosed
	go func() {
		decision, err := service.Mediate(g.ctx, in)
		f.callbackMu.Lock()
		defer f.callbackMu.Unlock()
		// Teardown owns cancellation; persist the late decision without using Envoy.
		f.decisionMu.Lock()
		ended := f.streamEnded
		f.decisionMu.Unlock()
		if ended && decision.Allow {
			decision.Allow = false
			decision.Record.AppliedOutcome = req.OutcomeDegraded
			decision.Record.DegradationReason = "canceled_before_upstream"
			decision.Record.UpstreamInvocation = req.UpstreamNotCalled
		}
		if !ended && decision.Allow && (g.ctx.Err() != nil || g.admission.Check(f.cfg.ActivationGate) != nil || f.route.ValidatePeer(f.callbacks.PeerInfo()) != nil) {
			decision.Allow = false
			decision.Record.AppliedOutcome = req.OutcomeDegraded
			decision.Record.DegradationReason = "local_validation"
			decision.Record.UpstreamInvocation = req.UpstreamNotCalled
		}
		f.finishResponseLocked(decision, err, ended)
	}()
	return Running
}

// Match the held reply to the exact unary JSON-RPC request whose activity
// references will be used for the delivery decision.
func matchesMCPToolResponse(requestBody []byte, response map[string]json.RawMessage) bool {
	request, err := protocolcontext.Object(requestBody)
	if err != nil {
		return false
	}
	var method, requestVersion, responseVersion string
	if json.Unmarshal(request["method"], &method) != nil || method != "tools/call" ||
		json.Unmarshal(request["jsonrpc"], &requestVersion) != nil || requestVersion != "2.0" ||
		json.Unmarshal(response["jsonrpc"], &responseVersion) != nil || responseVersion != "2.0" {
		return false
	}
	_, hasMethod := response["method"]
	result, hasResult := response["result"]
	rpcError, hasError := response["error"]
	if hasMethod || hasResult == hasError {
		return false
	}
	if hasError {
		result = rpcError
	}
	// MCP defines result and error as objects. Object already checked the
	// JSON validity, including duplicate keys in nested members.
	if len(result) == 0 || result[0] != '{' {
		return false
	}
	return sameMCPResponseID(request["id"], response["id"])
}

func sameMCPResponseID(requestID, responseID json.RawMessage) bool {
	if len(requestID) == 0 || len(responseID) == 0 {
		return false
	}
	if requestID[0] == '"' && responseID[0] == '"' {
		var request, response string
		return json.Unmarshal(requestID, &request) == nil && json.Unmarshal(responseID, &response) == nil && request == response
	}
	// Compare number tokens without floating-point rounding or accepting
	// a string identifier in place of a number.
	return (requestID[0] == '-' || requestID[0] >= '0' && requestID[0] <= '9') && bytes.Equal(requestID, responseID)
}

func (f *HTTPFilter) rejectResponseLocked(code int, reason string) Status {
	g := f.response
	if g == nil || g.terminal {
		return Running
	}
	decision, _ := f.cfg.Mediation.Reject(f.responseInputLocked(), errors.New(reason))
	f.annotateResponseLocked(&decision.Record)
	g.terminal = true
	g.cancel()
	if g.release != nil {
		g.release()
		g.release = nil
	}
	g.body = nil
	f.recordFinal(decision.Record)
	if cb, ok := f.callbacks.(ResponseCallbacks); ok {
		body := f.responseError()
		// A synchronous encoder reply can reenter teardown on the Envoy
		// worker while callbackMu is held. Dispatch off-worker, like mediation.
		go func() {
			f.callbackMu.Lock()
			defer f.callbackMu.Unlock()
			f.decisionMu.Lock()
			ended := f.streamEnded
			f.decisionMu.Unlock()
			if !ended {
				cb.SendResponseReply(code, body)
			}
		}()
	}
	return Running
}

func (f *HTTPFilter) annotateResponseLocked(record *req.Record) {
	g := f.response
	if record.BoundaryEvidence == nil {
		record.BoundaryEvidence = map[string]string{}
	}
	record.BoundaryEvidence["phase"] = "response_delivery"
	record.BoundaryEvidence["context_source"] = "observe_sdk"
	if f.route.Protocol == "mcp" {
		record.BoundaryEvidence["context_source"] = "request_activity"
	}
	record.BoundaryEvidence["upstream_semantics"] = "response_delivery"
	record.BoundaryEvidence["request_audit_record_id"] = g.request.ID
	record.BoundaryEvidence["request_span_id"] = g.request.SpanID
	f.decisionMu.Lock()
	completed := f.upstreamResponseComplete
	f.decisionMu.Unlock()
	record.BoundaryEvidence["request_upstream_invocation"] = "attempted"
	if completed {
		record.BoundaryEvidence["request_upstream_invocation"] = "completed"
	}
}

func (f *HTTPFilter) finishResponseLocked(decision mediation.Decision, err error, ended bool) {
	g := f.response
	if g.terminal {
		return
	}
	g.terminal = true
	g.cancel()
	if g.release != nil {
		g.release()
		g.release = nil
	}
	g.body = nil
	f.annotateResponseLocked(&decision.Record)
	f.recordFinal(decision.Record)
	if ended {
		return
	}
	cb := f.callbacks.(ResponseCallbacks)
	if err == nil && decision.Allow {
		cb.ContinueResponse()
		logApplication(decision.Record, "response_continue", 0)
	} else {
		cb.SendResponseReply(403, f.responseError())
		logApplication(decision.Record, "response_block", 403)
	}
}

func (f *HTTPFilter) responseError() string {
	id := json.RawMessage("null")
	var request map[string]json.RawMessage
	if json.Unmarshal(f.body, &request) == nil {
		if v := request["id"]; len(v) > 0 && len(v) <= 128 {
			id = v
		}
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32001, "message": "Response blocked by enforcement"}})
	return string(body)
}
