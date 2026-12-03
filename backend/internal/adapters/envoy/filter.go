// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// The HTTP filter adapts transport-neutral mediation to an Envoy-like HTTP
// callback model. The concrete Envoy ABI lives in cmd/ioc-sidecar-core.
package envoy

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/activitycontext"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type Status int

const (
	Continue Status = iota
	StopAndBuffer
	StopAndBufferWatermark
	Running
)

type HeaderMap interface {
	Get(string) string
	Set(string, string)
	Del(string)
}

type Callbacks interface {
	Continue()
	SendLocalReply(status int, body string)
	PeerInfo() PeerInfo
}

// ActivationGate validates local controller state before evaluation and release.
// It is independent of the CF failure posture and shared across filter streams.
type ActivationGate interface {
	Check() error
}

type Config struct {
	ResponseEnabled  bool
	ResponsePolicy   *ResponsePolicy
	ActiveSpanBridge bool
	Routes           RouteTable
	Mediation        mediation.Service
	MaxBodyBytes     int
	DecisionTimeout  time.Duration
	Boundary         *mediation.Boundary
	ActivationGate   ActivationGate
}

type HTTPFilter struct {
	response                 *responseGate
	upstreamResponseComplete bool
	cfg                      Config
	callbacks                Callbacks
	mediationCtx             context.Context
	cancelMediation          context.CancelFunc
	headers                  HeaderMap
	metadata                 mediation.Metadata
	route                    Route
	configured               bool
	deadlineError            error
	traceID                  string
	spanID                   string
	contentType              string
	body                     []byte
	bodyBytes                int64
	bodyTruncated            bool
	decision                 mediation.Decision
	decisionMu               sync.Mutex
	callbackMu               sync.Mutex
	started                  bool
	decisionReady            bool
	continued                bool
	localReply               bool
	streamEnded              bool
	completed                bool
	transportParent          string
	snapshot                 activity.Snapshot
	releaseSnapshot          func()
	releaseOnce              sync.Once
}

func NewHTTPFilter(cfg Config, callbacks Callbacks) *HTTPFilter {
	mediationCtx, cancelMediation := context.WithCancel(context.Background())
	return &HTTPFilter{cfg: cfg, callbacks: callbacks, mediationCtx: mediationCtx, cancelMediation: cancelMediation}
}

const ActiveTraceIDHeader = activitycontext.ActiveTraceIDHeader

const ActiveSpanIDHeader = activitycontext.ActiveSpanIDHeader

func (f *HTTPFilter) DecodeHeaders(headers HeaderMap, endStream bool) Status {
	f.headers = headers
	activeTrace, activeSpan, activeValid := activitycontext.ActiveSpanReference(headers)
	route, configured := f.cfg.Routes.Match(headers.Get(":path"))
	if f.cfg.Routes.HasClusterVariants(headers.Get(":path")) {
		route, configured = f.cfg.Routes.Match(headers.Get(":path"), f.callbacks.PeerInfo().UpstreamCluster)
	}
	if f.cfg.Routes.Direction == "inbound" {
		route, configured = f.cfg.Routes.MatchPeer(headers.Get(":path"), f.callbacks.PeerInfo())
	}
	if !configured {
		if len(f.cfg.Routes.ControlRoutes) > 0 && f.cfg.Routes.MatchControlPeer(headers.Get(":method"), headers.Get(":path"), f.callbacks.PeerInfo()) {
			// Explicit operational POST routes include telemetry and trusted ingress
			// forwarding; their body is part of that exact capability. Other
			// operational methods remain bodyless, as do protocol GET/DELETE controls.
			if (!endStream && headers.Get(":method") != "POST") || headers.Get("upgrade") != "" {
				return f.rejectUnmapped()
			}
			return Continue
		}
		if f.cfg.Routes.UnmatchedAction == "deny" {
			return f.rejectUnmapped()
		}
		return Continue
	}
	strict := f.strictRoute(route)
	if strict {
		// Strict generated business routes are POST-only. GET and DELETE are
		// capabilities only when explicitly listed on a protocol route.
		if strings.ContainsAny(headers.Get(":path"), "?#") || headers.Get("upgrade") != "" {
			return f.rejectUnmapped()
		}
		if headers.Get(":method") != "POST" {
			if hasMethod(route.ControlHTTPMethods, headers.Get(":method")) && endStream && route.ValidateControlPeer(f.callbacks.PeerInfo()) == nil {
				return Continue
			}
			return f.rejectUnmapped()
		}
	} else if len(route.JSONRPCMethods) > 0 && headers.Get(":method") != "POST" {
		return Continue
	}
	metadata := route.Metadata()
	f.configured = true
	f.metadata = metadata
	f.route = route
	budget := f.cfg.DecisionTimeout
	if budget <= 0 {
		budget = 2 * time.Second
	}
	deadline := time.Now().Add(budget)
	carrier := headers.Get("x-ioc-decision-deadline-ms")
	present := carrier != ""
	if values, ok := headers.(interface{ Values(string) []string }); ok {
		carriers := values.Values("x-ioc-decision-deadline-ms")
		present = len(carriers) > 0
		if len(carriers) > 1 {
			f.deadlineError = errors.New("multiple decision deadlines")
		}
	}
	if present {
		ms, err := strconv.ParseInt(carrier, 10, 64)
		if err != nil || ms <= 0 || strconv.FormatInt(ms, 10) != carrier {
			f.deadlineError = errors.New("invalid decision deadline")
		} else if proposed := time.UnixMilli(ms); !proposed.After(time.Now()) {
			f.deadlineError = errors.New("expired decision deadline")
		} else if proposed.Before(deadline) {
			deadline = proposed
		}
	}
	f.mediationCtx, f.cancelMediation = context.WithDeadline(f.mediationCtx, deadline)
	parent := headers.Get("traceparent")
	parentPresent, parentSingleton := parent != "", true
	if values, ok := headers.(interface{ Values(string) []string }); ok {
		parents := values.Values("traceparent")
		parentPresent, parentSingleton = len(parents) > 0, len(parents) == 1
	}
	f.transportParent = parent
	if !parentPresent && f.cfg.ActiveSpanBridge {
		if activeValid {
			f.traceID, f.spanID = activeTrace, activeSpan
		}
	} else if parent == "" && f.route.ActivityContext == "" && !f.cfg.ActiveSpanBridge {
		f.traceID = activitycontext.EnsureTraceparent(headers)
		f.spanID = strings.Split(headers.Get("traceparent"), "-")[2]
	} else if traceID, valid := activitycontext.ValidTraceparent(parent); valid && (!f.cfg.ActiveSpanBridge || parentSingleton) {
		f.traceID = traceID
		f.spanID = strings.Split(parent, "-")[2]
	}
	if parent == "" {
		f.transportParent = headers.Get("traceparent")
	}
	f.contentType = headers.Get("content-type")
	if f.route.ActivityProfile == "boundary" {
		if f.cfg.Boundary == nil || f.cfg.MaxBodyBytes <= 0 {
			return f.rejectAdmission(503, "boundary profile is not configured")
		}
		if (parent != "" || f.cfg.ActiveSpanBridge) && f.traceID == "" {
			return f.rejectAdmission(400, "invalid transport context")
		}
		mediaType, _, err := mime.ParseMediaType(f.contentType)
		if err != nil || (mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json")) || headers.Get("upgrade") != "" {
			return f.rejectAdmission(415, "unsupported boundary input profile")
		}
		release, ok := f.cfg.Boundary.Acquire()
		if !ok {
			return f.rejectAdmission(503, "snapshot capacity exhausted")
		}
		f.releaseSnapshot = release
		deadline, _ := f.mediationCtx.Deadline()
		if holdDeadline := time.Now().Add(f.cfg.Boundary.HoldBudget); holdDeadline.Before(deadline) {
			deadline = holdDeadline
		}
		f.cancelMediation()
		f.mediationCtx, f.cancelMediation = context.WithDeadline(context.Background(), deadline)
		// Headers are captured before starting the acquisition deadline. Native
		// callbacks are serialized against teardown by callbackMu.
		if !parentPresent && f.cfg.ActiveSpanBridge && activeValid {
			f.mediationCtx = activity.WithParentReference(f.mediationCtx, activity.Reference{TraceID: activeTrace, SpanID: activeSpan})
		}
		f.snapshot = activity.Snapshot{MASID: f.metadata.MASID, Source: f.metadata.SourceAgentID, Destination: f.metadata.DestinationAgentID, Method: headers.Get(":method"), Path: headers.Get(":path"), Authority: headers.Get(":authority"), Cluster: f.route.UpstreamCluster, ContentType: f.contentType}
		ctx := f.mediationCtx
		go func() {
			<-ctx.Done()
			if ctx.Err() == context.DeadlineExceeded {
				f.rejectAdmission(408, "boundary input acquisition timed out")
			}
		}()
	}
	deadlineState := "default"
	if present {
		deadlineState = "received"
	}
	if f.deadlineError != nil {
		deadlineState = "invalid"
	}
	deadline, _ = f.mediationCtx.Deadline()
	slog.InfoContext(f.mediationCtx, "Mediated HTTP headers received", "stage", "headers.received", "adapter", "envoy", "route", f.route.Path, "protocol", metadata.Protocol, "mas_id", metadata.MASID, "source_agent_id", metadata.SourceAgentID, "destination_agent_id", metadata.DestinationAgentID, "identity_source", "configured_route", "activity_context", f.route.ActivityContext, "http_trace_id", f.traceID, "http_span_id", f.spanID, "traceparent_present", parentPresent, "traceparent_generated", parent == "" && f.route.ActivityContext == "" && !f.cfg.ActiveSpanBridge, "active_span_bridge", !parentPresent && f.cfg.ActiveSpanBridge && activeValid, "content_type", f.contentType, "decision_deadline_source", deadlineState, "decision_deadline", deadline)
	if endStream {
		return f.startMediation()
	}
	return StopAndBufferWatermark
}

func (f *HTTPFilter) DecodeData(body []byte, endStream bool) Status {
	if !f.configured {
		return Continue
	}
	f.bodyBytes += int64(len(body))
	remaining := f.cfg.MaxBodyBytes - len(f.body)
	if remaining > 0 {
		if remaining > len(body) {
			remaining = len(body)
		}
		f.body = append(f.body, body[:remaining]...)
	}
	if remaining < len(body) {
		f.bodyTruncated = true
		if f.route.ActivityProfile == "boundary" || f.jsonRPCSelection() {
			return f.rejectAdmission(413, "boundary input exceeds complete snapshot limit")
		}
	}
	if !endStream {
		return StopAndBufferWatermark
	}
	return f.startMediation()
}

// DecodeTrailers completes a buffered request that has no final data frame.
// Envoy delivers this callback instead of DecodeData(..., true) for requests
// whose body is followed by trailers.
func (f *HTTPFilter) DecodeTrailers() Status {
	if !f.configured {
		return Continue
	}
	if f.route.ActivityProfile == "boundary" {
		return f.rejectAdmission(415, "trailers are outside the boundary input profile")
	}
	return f.startMediation()
}

func (f *HTTPFilter) startMediation() Status {
	if f.jsonRPCSelection() {
		// JSON-RPC member names are case-sensitive. Struct decoding folds
		// keys such as METHOD, unlike the application's exact-key dispatch.
		var rpc map[string]json.RawMessage
		var selectedMethod string
		var parseErr error
		if f.strictRoute(f.route) {
			rpc, parseErr = protocolcontext.Object(f.body)
		} else {
			parseErr = json.Unmarshal(f.body, &rpc)
		}
		if parseErr != nil || json.Unmarshal(rpc["method"], &selectedMethod) != nil || selectedMethod == "" {
			return f.rejectAdmission(400, "invalid JSON-RPC envelope")
		}
		selected := false
		for _, method := range f.route.JSONRPCMethods {
			if method == selectedMethod {
				selected = true
			}
		}
		if !selected && f.strictRoute(f.route) {
			if !hasMethod(f.route.JSONRPCControlMethods, selectedMethod) || f.route.ValidateControlPeer(f.callbacks.PeerInfo()) != nil {
				return f.rejectAdmission(403, "unapproved JSON-RPC operation or peer binding")
			}
		}
		if !selected {
			f.callbackMu.Lock()
			defer f.callbackMu.Unlock()
			f.decisionMu.Lock()
			if f.started {
				f.decisionMu.Unlock()
				return Running
			}
			f.started, f.configured = true, false
			f.decisionMu.Unlock()
			f.cancelMediation()
			f.releaseOnce.Do(func() {
				if f.releaseSnapshot != nil {
					f.releaseSnapshot()
				}
			})
			return Continue
		}
	}
	if f.route.ActivityProfile == "boundary" {
		if !json.Valid(f.body) || activitycontext.HasActivityCarrier(f.body) {
			return f.rejectAdmission(400, "invalid JSON or conflicting application activity")
		}
		f.snapshot.Body = append([]byte(nil), f.body...)
	}
	if f.start() {
		go f.mediate()
	}
	return Running
}

func (f *HTTPFilter) start() bool {
	f.decisionMu.Lock()
	defer f.decisionMu.Unlock()
	if f.started {
		return false
	}
	f.started = true
	return true
}

// rejectAdmission can be called by the decoder or the bounded receive timer.
// It never runs CF, publishes partial evidence, or applies availability fail-open.
func (f *HTTPFilter) rejectAdmission(code int, message string) Status {
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	f.decisionMu.Lock()
	if f.streamEnded || f.started {
		f.decisionMu.Unlock()
		return Running
	}
	f.started = true
	auditTraceID := f.traceID
	if auditTraceID == "" {
		auditTraceID = activitycontext.RandomHex(16)
	}
	// Correlate the local rejection without rewriting invalid caller context
	// or inventing a protected activity span that was never published.
	in := mediation.Input{Metadata: f.metadata, TraceID: auditTraceID, SpanID: "", ContentType: f.contentType}
	f.decision, _ = f.cfg.Mediation.Reject(in, errors.New(message))
	f.decision.Record.DegradationReason = "stage=snapshot trigger=admission_failure"
	f.decisionReady = true
	f.localReply = true
	f.decisionMu.Unlock()
	f.callbacks.SendLocalReply(code, message+"\n")
	return Running
}

func (f *HTTPFilter) mediate() {
	var referenceErr error
	metadata := f.metadata
	var activity activitycontext.Activity
	if f.route.ActivityContext == "a2a_observe" {
		activity, referenceErr = activitycontext.A2A(f.body, f.bodyTruncated)
	} else if f.route.ActivityContext == "mcp_observe" {
		activity, referenceErr = activitycontext.MCP(f.body, f.bodyTruncated, f.traceID, f.spanID)
	}
	if referenceErr == nil && activity.TraceID != "" {
		f.traceID, f.spanID = activity.TraceID, activity.SpanID
		metadata.Extra = activity.Extra()
	}
	level := slog.LevelInfo
	if referenceErr != nil {
		level = slog.LevelWarn
	}
	source := contextSource(f.route.ActivityContext, f.body, referenceErr)
	if f.cfg.ActiveSpanBridge && f.transportParent == "" && f.traceID != "" && (f.route.ActivityContext == "" || f.route.ActivityContext == "http") {
		source = "envoy.active_span"
	}
	slog.Log(f.mediationCtx, level, "Enforcement activity context resolved", "stage", "context.resolved", "adapter", "envoy", "route", f.route.Path, "protocol", metadata.Protocol, "mas_id", metadata.MASID, "source_agent_id", metadata.SourceAgentID, "destination_agent_id", metadata.DestinationAgentID, "trace_id", f.traceID, "span_id", f.spanID, "context_source", source, "valid", referenceErr == nil && f.traceID != "" && f.spanID != "", "body_truncated", f.bodyTruncated)
	in := mediation.Input{Metadata: metadata, TraceID: f.traceID, SpanID: f.spanID, ContentType: f.contentType, Body: f.body, BodyTruncated: f.bodyTruncated, OriginalBodyBytes: f.bodyBytes}
	if f.route.ActivityProfile == "boundary" {
		in.SpanID = ""
	}
	// Serialize access to Envoy-owned state with teardown, just like terminal
	// callbacks. Do not hold this lock while waiting for CF.
	f.callbackMu.Lock()
	f.decisionMu.Lock()
	ended := f.streamEnded
	f.decisionMu.Unlock()
	if ended {
		f.callbackMu.Unlock()
		return
	}
	peer := f.callbacks.PeerInfo()
	peerErr := f.route.ValidatePeer(peer)
	admission, activationErr := runtimegate.Begin(f.cfg.ActivationGate)
	f.callbackMu.Unlock()
	var decision mediation.Decision
	var err error
	// Report only the rejection category, never request data or an error that
	// could contain credentials, projection paths or a transport response.
	rejectInput := func(cause error, category string) (mediation.Decision, error) {
		slog.Warn("Enforcement initial validation rejected", "stage", "enforcement.validation_rejected", "cause", category)
		return f.cfg.Mediation.Reject(in, cause)
	}
	if referenceErr != nil {
		decision, err = rejectInput(referenceErr, "activity_context")
	} else if f.deadlineError != nil {
		decision, err = rejectInput(f.deadlineError, "decision_deadline")
	} else if f.mediationCtx.Err() != nil {
		decision, err = rejectInput(f.mediationCtx.Err(), "decision_context")
	} else if activationErr != nil {
		decision, err = rejectInput(activationErr, "activation")
	} else if peerErr != nil {
		slog.Warn("Envoy peer binding rejected", "stage", "peer.rejected", "cause", peerErr, "certificate_validated", peer.CertificateValidated, "uri_san_count", len(peer.URISANs), "upstream_cluster", peer.UpstreamCluster)
		decision, err = rejectInput(peerErr, "peer_binding")
	} else {
		if f.route.ActivityProfile == "boundary" {
			decision, err = f.cfg.Boundary.Mediate(f.mediationCtx, f.cfg.Mediation, in, f.snapshot, f.transportParent)
		} else {
			decision, err = f.cfg.Mediation.Mediate(f.mediationCtx, in)
		}
	}
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	f.decisionMu.Lock()
	f.decision = decision
	f.decisionReady = true
	if f.streamEnded {
		if decision.Allow {
			decision.Allow = false
			decision.Record.AppliedOutcome = req.OutcomeDegraded
			decision.Record.DegradationReason = "canceled_before_upstream"
			decision.Record.UpstreamInvocation = req.UpstreamNotCalled
			f.decision = decision
		}
		f.completed = true
		f.decisionMu.Unlock()
		logApplication(decision.Record, "canceled", 0)
		f.recordFinal(decision.Record)
		return
	}
	f.decisionMu.Unlock()
	// Recheck before forwarding: CF may have taken time and a changed route
	// must never reuse a disposition for another destination.
	if decision.Allow {
		peerErr := f.route.ValidatePeer(f.callbacks.PeerInfo())
		if peerErr == nil && f.route.ActivityProfile == "boundary" && (f.headers.Get(":path") != f.snapshot.Path || f.headers.Get(":method") != f.snapshot.Method || f.headers.Get(":authority") != f.snapshot.Authority || f.headers.Get("content-type") != f.snapshot.ContentType) {
			peerErr = errors.New("forwarding snapshot changed")
		}
		if activationErr := admission.Check(f.cfg.ActivationGate); peerErr != nil || activationErr != nil || f.mediationCtx.Err() != nil {
			slog.Warn("Enforcement release validation rejected", "stage", "enforcement.release_rejected", "adapter", "envoy", "trace_id", decision.Record.TraceID, "span_id", decision.Record.SpanID, "peer_binding_valid", peerErr == nil, "activation_valid", activationErr == nil, "decision_context_valid", f.mediationCtx.Err() == nil)
			decision.Allow = false
			decision.Record.AppliedOutcome = req.OutcomeDegraded
			decision.Record.DegradationReason = "local_validation"
			decision.Record.UpstreamInvocation = req.UpstreamNotCalled
			err = mediation.ErrInvalidInput
			f.decisionMu.Lock()
			f.decision = decision
			f.decisionMu.Unlock()
		}
	}
	if err != nil {
		if errors.Is(err, mediation.ErrInvalidInput) {
			f.markLocalReply()
			f.reply(decision, 403, "blocked: invalid enforcement input or peer binding\n")
			return
		}
		if errors.Is(err, mediation.ErrUnsupportedDisposition) {
			f.markLocalReply()
			f.reply(decision, 502, "unsupported enforcement disposition\n")
			return
		}
		if decision.Record.AppliedOutcome == req.OutcomeDegraded && strings.HasPrefix(decision.Record.DegradationReason, "posture=fail_closed ") {
			f.markLocalReply()
			f.reply(decision, 403, "blocked: enforcement unavailable\n")
			return
		}
		f.markLocalReply()
		f.reply(decision, 503, "enforcement unavailable\n")
		return
	}
	if !decision.Allow {
		f.markLocalReply()
		f.reply(decision, 403, "blocked by enforcement\n")
		return
	}
	if removable, ok := f.headers.(interface{ Del(string) }); ok {
		removable.Del("x-ioc-decision-deadline-ms")
	}
	f.markContinued()
	f.callbacks.Continue()
	logApplication(decision.Record, "continue", 0)
}

func (f *HTTPFilter) reply(decision mediation.Decision, status int, body string) {
	f.callbacks.SendLocalReply(status, body)
	logApplication(decision.Record, "local_reply", status)
}

func (f *HTTPFilter) markLocalReply() {
	f.decisionMu.Lock()
	f.localReply = true
	f.decisionMu.Unlock()
}

func (f *HTTPFilter) markContinued() {
	f.decisionMu.Lock()
	f.continued = true
	f.decisionMu.Unlock()
}

func (f *HTTPFilter) EncodeHeaders(headers HeaderMap, endStream bool) Status {
	return f.encodeResponseHeaders(headers, endStream)
}

func (f *HTTPFilter) EncodeData(body []byte, endStream bool) Status {
	return f.encodeResponseData(body, endStream)
}

// EncodeTrailers completes an upstream response that ends in trailers rather
// than a final data frame.
func (f *HTTPFilter) EncodeTrailers() Status {
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	if f.response != nil {
		return f.rejectResponseLocked(415, "response trailers unsupported")
	}
	return Continue
}

// CompleteUpstreamResponse records a completed upstream invocation after the
// transport adapter has confirmed that the terminal response came from an
// upstream peer. Generic encode callbacks are insufficient: Envoy invokes them
// for router-generated local errors too.
func (f *HTTPFilter) CompleteUpstreamResponse() {
	f.decisionMu.Lock()
	f.upstreamResponseComplete = true
	f.decisionMu.Unlock()
	f.completeUpstream()
}

// completeUpstream is called only after a transport adapter confirms an
// upstream response. callbacks.Continue() can happen only after mediate() has
// written f.decision. The decisionMu lock guards the field access.
func (f *HTTPFilter) completeUpstream() {
	f.decisionMu.Lock()
	if f.completed || !f.decision.Allow {
		f.decisionMu.Unlock()
		return
	}
	f.completed = true
	decision := f.decision
	f.decisionMu.Unlock()
	if err := f.cfg.Mediation.CompleteUpstream(context.Background(), decision.Record); err != nil {
		slog.Error("sidecar audit completion failed", "audit_record_id", decision.Record.ID, "trace_id", decision.Record.TraceID, "span_id", f.spanID, "error", err)
	}
}

// OnStreamComplete records a disposition only after Envoy has completed the
// stream. It also stops mediation which has not reached a terminal callback.
func (f *HTTPFilter) OnStreamComplete() {
	f.finishStream()
}

// OnDestroy may be called without a preceding completion callback. It shares
// the same cancellation and final-record semantics as OnStreamComplete.
func (f *HTTPFilter) OnDestroy() {
	f.finishStream()
}

func (f *HTTPFilter) finishStream() {
	// Serialize terminal Envoy callbacks against stream teardown. A terminal
	// callback must never run after Envoy begins destroying this filter.
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	f.cancelMediation()
	if g := f.response; g != nil && !g.terminal {
		g.cancel()
		if !g.started {
			decision, _ := f.cfg.Mediation.Reject(f.responseInputLocked(), context.Canceled)
			f.finishResponseLocked(decision, context.Canceled, true)
		}
	}
	f.releaseOnce.Do(func() {
		if f.releaseSnapshot != nil {
			f.releaseSnapshot()
		}
	})
	if !f.configured {
		return
	}
	f.decisionMu.Lock()
	f.streamEnded = true
	if f.completed || !f.decisionReady || (!f.continued && !f.localReply) {
		f.decisionMu.Unlock()
		return
	}
	f.completed = true
	decision := f.decision
	f.decisionMu.Unlock()
	f.recordFinal(decision.Record)
}

func (f *HTTPFilter) recordFinal(record req.Record) {
	if err := f.cfg.Mediation.RecordFinal(context.Background(), record); err != nil {
		slog.Error("sidecar audit final record failed", "audit_record_id", record.ID, "trace_id", record.TraceID, "span_id", f.spanID, "error", err)
	}
}

func hasMethod(methods []string, selected string) bool {
	for _, method := range methods {
		if method == selected {
			return true
		}
	}
	return false
}

func (f *HTTPFilter) strictRoute(route Route) bool {
	return f.cfg.Routes.UnmatchedAction == "deny" || route.JSONRPCControlMethods != nil || route.ControlHTTPMethods != nil
}

func (f *HTTPFilter) jsonRPCSelection() bool {
	return len(f.route.JSONRPCMethods) > 0 || len(f.route.JSONRPCControlMethods) > 0
}

// Unmapped traffic has no canonical identity or protected activity reference.
// Deny it locally without creating a fabricated mediation/audit input.
func (f *HTTPFilter) rejectUnmapped() Status {
	f.callbackMu.Lock()
	defer f.callbackMu.Unlock()
	f.decisionMu.Lock()
	if f.streamEnded || f.started {
		f.decisionMu.Unlock()
		return Running
	}
	f.started, f.localReply = true, true
	f.decisionMu.Unlock()
	f.callbacks.SendLocalReply(403, "blocked: unapproved HTTP route or method\n")
	return Running
}
