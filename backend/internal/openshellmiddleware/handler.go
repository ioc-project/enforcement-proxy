// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshellmiddleware

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ext "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/extensionv1"
	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type pending struct {
	record           req.Record
	context          req.MiddlewareContext
	started, expires time.Time
	ambiguous        bool
	control          bool
}

type Handler struct {
	pb.UnimplementedSupervisorMiddlewareServer
	pb.UnimplementedHttpResponsePreReturnServer
	config              Config
	core                mediation.Service
	auth                *authenticator
	gate                runtimegate.Checker
	maxBody             int
	timeout             time.Duration
	slots               chan struct{}
	responseSlots       chan struct{}
	mu                  sync.Mutex
	pending             map[string]pending
	responseDiagnostics responseDiagnostics
}

func NewHandler(c Config, core mediation.Service, publicKey []byte, maxBody int, timeout time.Duration) (*Handler, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	gate, err := c.Activation.New()
	if err != nil {
		return nil, err
	}
	return newHandler(c, core, publicKey, maxBody, timeout, gate)
}

func newHandler(c Config, core mediation.Service, key []byte, maxBody int, timeout time.Duration, gate runtimegate.Checker) (*Handler, error) {
	if core.CF == nil || core.Store == nil || core.FailurePosture == mediation.FailOpen || maxBody <= 0 || maxBody > MaxPlatformBodyBytes || timeout <= 0 || timeout > 30*time.Second || gate == nil {
		return nil, errors.New("middleware requires CF, delivery, fail_closed, activation and bounded limits")
	}
	auth, err := newAuthenticator(key, c.GatewayID, c.Audience)
	if err != nil {
		return nil, err
	}
	core.FailurePosture = mediation.FailClosed
	return &Handler{config: c, core: core, auth: auth, gate: gate, maxBody: maxBody, timeout: timeout, slots: make(chan struct{}, 32), responseSlots: make(chan struct{}, 32), pending: map[string]pending{}}, nil
}

func (h *Handler) Describe(ctx context.Context, in *pb.MiddlewareDescribeRequest) (*pb.MiddlewareManifest, error) {
	if err := h.auth.verify(ctx, ""); err != nil {
		return nil, status.Error(codes.Unauthenticated, "invalid extension credential")
	}
	peer := in.GetGateway()
	if peer.GetProtocolVersion().GetMajor() != 1 {
		return nil, status.Error(codes.FailedPrecondition, "unsupported extension protocol")
	}
	for _, capability := range peer.GetRequiredCapabilities() {
		if capability != Capability {
			return nil, status.Error(codes.FailedPrecondition, "unsupported extension capability")
		}
	}
	return &pb.MiddlewareManifest{Name: "ioc-openshell", ExpectedAudience: h.config.Audience, Extension: &ext.PeerMetadata{ProtocolVersion: &ext.ProtocolVersion{Major: 1}, ImplementationName: "ioc/openshell", ImplementationVersion: "0.1.0", SupportedCapabilities: []string{Capability}}, Bindings: []*pb.MiddlewareBinding{
		{Operation: pb.SupervisorMiddlewareOperation_SUPERVISOR_MIDDLEWARE_OPERATION_HTTP_REQUEST, Phase: pb.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_PRE_CREDENTIALS, MaxPayloadBytes: uint64(h.maxBody)},
		{Operation: pb.SupervisorMiddlewareOperation_SUPERVISOR_MIDDLEWARE_OPERATION_HTTP_RESPONSE, Phase: pb.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_PRE_RETURN, MaxPayloadBytes: uint64(h.maxBody)},
	}}, nil
}

func (h *Handler) ValidateConfig(ctx context.Context, in *pb.ValidateConfigRequest) (*pb.ValidateConfigResponse, error) {
	if err := h.auth.verify(ctx, ""); err != nil {
		return nil, status.Error(codes.Unauthenticated, "invalid extension credential")
	}
	valid := len(in.GetConfig().GetFields()) == 0
	reason := ""
	if !valid {
		reason = "policy config must be empty; identities and decisions are operator-owned"
	}
	return &pb.ValidateConfigResponse{Valid: valid, Reason: reason}, nil
}

func (h *Handler) sandbox(ctx context.Context, c *pb.RequestContext) (Sandbox, error) {
	if c == nil || !boundedID(c.GetSandboxId()) || !boundedID(c.GetRequestId()) {
		return Sandbox{}, status.Error(codes.InvalidArgument, "invalid request context")
	}
	if err := h.auth.verify(ctx, c.GetSandboxId()); err != nil {
		return Sandbox{}, status.Error(codes.Unauthenticated, "invalid extension credential")
	}
	for _, s := range h.config.Sandboxes {
		if s.ID == c.SandboxId {
			return s, nil
		}
	}
	return Sandbox{}, status.Error(codes.PermissionDenied, "unregistered sandbox")
}

func stringPort(port uint32) string { return strconv.FormatUint(uint64(port), 10) }

func (s Sandbox) route(target *pb.HttpRequestTarget, body []byte) (Route, error) {
	if target == nil || target.Query != "" {
		return Route{}, errors.New("unregistered request target")
	}
	for _, route := range s.Routes {
		if route.Scheme != target.Scheme || route.Host != target.Host || route.Port != target.Port || route.Method != target.Method || route.Path != target.Path {
			continue
		}
		if len(route.JSONRPCMethods) == 0 {
			if route.Control && len(body) != 0 {
				return Route{}, errors.New("MCP stream/session control must not carry a message")
			}
			return route, nil
		}
		object, err := protocolcontext.Object(body)
		if err != nil {
			return Route{}, err
		}
		var method string
		if json.Unmarshal(object["method"], &method) != nil {
			return Route{}, errors.New("invalid JSON-RPC method")
		}
		for _, allowed := range route.JSONRPCMethods {
			if allowed == method {
				return route, nil
			}
		}
	}
	return Route{}, errors.New("unregistered request target")
}

func header(headers []*pb.HttpHeader, name string) (string, error) {
	value, count := "", 0
	for _, h := range headers {
		if strings.EqualFold(h.GetName(), name) {
			value = h.GetValue()
			count++
		}
	}
	if count > 1 {
		return "", errors.New("duplicate protected metadata")
	}
	return value, nil
}

func reference(route Route, body []byte, headers []*pb.HttpHeader) (protocolcontext.Reference, error) {
	parent, err := header(headers, "traceparent")
	if err != nil {
		return protocolcontext.Reference{}, err
	}
	var httpTrace, httpSpan string
	if parent != "" {
		if trace, valid := protocolcontext.ValidTraceparent(parent); valid && parent == strings.ToLower(parent) && strings.HasPrefix(parent, "00-") {
			httpTrace, httpSpan = trace, strings.Split(parent, "-")[2]
		} else {
			return protocolcontext.Reference{}, errors.New("invalid HTTP activity carrier")
		}
	}
	switch route.ActivityContext {
	case "a2a_observe":
		return protocolcontext.A2A(body, false)
	case "mcp_observe":
		return protocolcontext.MCP(body, false, httpTrace, httpSpan)
	case "http":
		if httpTrace == "" {
			return protocolcontext.Reference{}, errors.New("HTTP activity required")
		}
		return protocolcontext.Reference{TraceID: httpTrace, SpanID: httpSpan}, nil
	default:
		return protocolcontext.Reference{}, errors.New("unsupported activity carrier")
	}
}

func (h *Handler) EvaluateHttpRequest(ctx context.Context, in *pb.HttpRequestEvaluation) (result *pb.HttpRequestResult, resultErr error) {
	sandbox, err := h.sandbox(ctx, in.GetContext())
	if err != nil {
		return nil, err
	}
	recorded := false
	// Authentication establishes the workload identity first. Local admission
	// failures must remain visible without calling CF or capturing a rejected body.
	defer func() {
		if !recorded && resultErr != nil {
			h.rejectInput(ctx, sandbox, in, resultErr)
		}
	}()
	if in.Phase != pb.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_PRE_CREDENTIALS || len(in.GetConfig().GetFields()) != 0 {
		return nil, status.Error(codes.InvalidArgument, "unsupported phase or config")
	}
	if len(in.Body) > h.maxBody {
		return nil, status.Error(codes.ResourceExhausted, "request body exceeds limit")
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		return nil, status.Error(codes.ResourceExhausted, "authorization capacity exhausted")
	}
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	if ctx.Err() != nil {
		return nil, status.Error(codes.DeadlineExceeded, "authorization deadline expired")
	}
	route, err := sandbox.route(in.Target, in.Body)
	if err != nil {
		h.rejectInput(ctx, sandbox, in, err)
		return &pb.HttpRequestResult{Decision: pb.Decision_DECISION_DENY, ReasonCode: "unregistered_route"}, nil
	}
	if route.Control {
		// Native startup needs discovery before business admission is activated.
		// Config validation restricts this exception to exact MCP control methods.
		if ctx.Err() != nil {
			return nil, status.Error(codes.DeadlineExceeded, "protocol control deadline expired")
		}
		// Remember admitted control traffic without fabricating a CF decision.
		// POST control and tools/call share a URL, so the response alone cannot
		// classify an intentional skip safely.
		h.retain(pending{control: true, expires: time.Now().Add(5 * time.Minute),
			context: req.MiddlewareContext{SandboxID: sandbox.ID, RequestID: in.Context.RequestId,
				Scheme: route.Scheme, Host: route.Host, Port: route.Port, Method: route.Method, Path: route.Path}})
		return &pb.HttpRequestResult{Decision: pb.Decision_DECISION_ALLOW, ReasonCode: "protocol_control"}, nil
	}
	admission, err := runtimegate.Begin(h.gate)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "inactive middleware binding")
	}
	started := time.Now()
	if deadline, e := header(in.Headers, "x-ioc-decision-deadline-ms"); e != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid decision deadline")
	} else if deadline != "" {
		ms, e := strconv.ParseInt(deadline, 10, 64)
		if e != nil || ms <= 0 || strconv.FormatInt(ms, 10) != deadline || !time.UnixMilli(ms).After(time.Now()) {
			return nil, status.Error(codes.InvalidArgument, "invalid decision deadline")
		}
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, time.UnixMilli(ms))
		defer stop()
	}
	deadline, _ := ctx.Deadline()
	decisionCtx, stopDecision := context.WithDeadline(ctx, deadline.Add(-min(time.Until(deadline)/10, 100*time.Millisecond)))
	defer stopDecision()
	activity, refErr := reference(route, in.Body, in.Headers)
	contentType, contentErr := header(in.Headers, "content-type")
	metadata := mediation.Metadata{MASID: sandbox.MASID, SourceAgentID: sandbox.AgentID, DestinationAgentID: route.DestinationAgentID, Protocol: route.Protocol, Route: route.Method + " " + route.Scheme + "://" + route.Host + ":" + stringPort(route.Port) + route.Path, ItemKind: route.ItemKind, OperatingModel: "hosted", Transport: cf.TransportHTTP, Extra: activity.Extra()}
	if metadata.Extra == nil {
		metadata.Extra = map[string]string{}
	}
	metadata.Extra[cf.KeyAdapter] = cf.AdapterOpenShellMiddleware
	input := mediation.Input{Metadata: metadata, TraceID: activity.TraceID, SpanID: activity.SpanID, ContentType: contentType, Body: in.Body}
	var decision mediation.Decision
	if refErr != nil || contentErr != nil {
		decision, err = h.core.RejectAuthorization(input, errors.New("invalid activity metadata"))
	} else if err = decisionCtx.Err(); err != nil {
		decision, err = h.core.RejectAuthorization(input, err)
	} else {
		decision, err = h.core.Authorize(decisionCtx, input)
	}
	if decision.Allow && (decisionCtx.Err() != nil || admission.Check(h.gate) != nil) {
		decision.Allow = false
		decision.Record.DegradationReason = "authorization_expired_or_revoked"
		err = runtimegate.ErrInactive
	}
	if err != nil && decision.Record.DegradationReason == "" {
		decision.Record.DegradationReason = "unsupported_disposition"
	}
	mc := req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: in.Context.RequestId, GatewayID: h.config.GatewayID, SandboxID: sandbox.ID, Method: route.Method, Scheme: route.Scheme, Host: route.Host, Port: route.Port, Path: route.Path}
	decision.Record.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: mc, LatencyMs: time.Since(started).Milliseconds()}
	h.record(ctx, decision.Record)
	recorded = true
	result = &pb.HttpRequestResult{Decision: pb.Decision_DECISION_DENY, ReasonCode: "cf_denied"}
	if err != nil {
		result.ReasonCode = "authorization_failed"
	}
	if decision.Allow {
		result.Decision, result.ReasonCode = pb.Decision_DECISION_ALLOW, "allowed"
		retained := decision.Record
		retained.SubmittedForm = req.CapturedForm{ContentType: retained.SubmittedForm.ContentType}
		h.retain(pending{record: retained, context: mc, started: started, expires: started.Add(5 * time.Minute)})
	}
	return result, nil
}

func (h *Handler) rejectInput(ctx context.Context, sandbox Sandbox, in *pb.HttpRequestEvaluation, cause error) {
	ref, _ := reference(Route{ActivityContext: "http"}, nil, in.Headers)
	input := mediation.Input{Metadata: mediation.Metadata{MASID: sandbox.MASID, SourceAgentID: sandbox.AgentID, Transport: cf.TransportHTTP, Extra: map[string]string{cf.KeyAdapter: cf.AdapterOpenShellMiddleware}}, TraceID: ref.TraceID, SpanID: ref.SpanID}
	decision, _ := h.core.RejectAuthorization(input, cause)
	mc := req.MiddlewareContext{EvaluationID: uuid.NewString(), RequestID: in.Context.RequestId, GatewayID: h.config.GatewayID, SandboxID: sandbox.ID}
	if t := in.Target; t != nil && len(t.Method)+len(t.Scheme)+len(t.Host)+len(t.Path) <= 8192 && !strings.ContainsFunc(t.Method+t.Scheme+t.Host+t.Path, unicode.IsControl) {
		mc.Method, mc.Scheme, mc.Host, mc.Path, mc.Port = t.Method, t.Scheme, t.Host, t.Path, t.Port
	}
	decision.Record.MiddlewareAuthorization = &req.MiddlewareAuthorization{Context: mc}
	h.record(ctx, decision.Record)
}

func (h *Handler) record(ctx context.Context, record req.Record) {
	if err := h.core.RecordFinal(context.WithoutCancel(ctx), record); err != nil {
		slog.Error("OpenShell audit enqueue failed", "audit_record_id", record.ID, "error", err)
	}
}

func pendingKey(sandbox, request string) string { return sandbox + "|" + request }
func (h *Handler) retain(p pending) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	for key, entry := range h.pending {
		if !now.Before(entry.expires) {
			delete(h.pending, key)
			if !entry.control {
				h.responseDiagnostics.add(responseExpired)
			}
		}
	}
	key := pendingKey(p.context.SandboxID, p.context.RequestID)
	if previous, exists := h.pending[key]; exists {
		// Keep the ambiguity marker for the whole correlation window. Removing
		// it would let a third use of the ID match an older response.
		expires := p.expires
		if previous.expires.After(expires) {
			expires = previous.expires
		}
		h.pending[key] = pending{ambiguous: true, control: previous.control && p.control, expires: expires}
		if !previous.control || !p.control {
			h.responseDiagnostics.add(responseAmbiguous)
		}
		return
	}
	if len(h.pending) >= 1024 {
		if p.control {
			h.responseDiagnostics.add(controlTrackingFull)
		} else {
			h.responseDiagnostics.add(responseCorrelationFull)
		}
		return
	}
	h.pending[key] = p
}
func (h *Handler) take(sandbox, request string) (pending, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := pendingKey(sandbox, request)
	p, ok := h.pending[key]
	if !ok {
		h.responseDiagnostics.add(responseUnlinked)
		return pending{}, false
	}
	if p.ambiguous && time.Now().Before(p.expires) {
		if p.control {
			h.responseDiagnostics.add(responseControlSkip)
		} else {
			h.responseDiagnostics.add(responseAmbiguous)
		}
		return pending{}, false
	}
	delete(h.pending, key)
	if !time.Now().Before(p.expires) {
		if p.control {
			h.responseDiagnostics.add(responseControlSkip)
		} else {
			h.responseDiagnostics.add(responseExpired)
		}
		return pending{}, false
	}
	return p, true
}
