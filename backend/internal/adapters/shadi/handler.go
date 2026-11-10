// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/admission"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type Handler struct {
	gate     runtimegate.Checker
	config   Config
	core     mediation.Service
	maxBody  int64
	timeout  time.Duration
	requests *admission.Semaphore
}

func NewHandler(c Config, core mediation.Service, maxBody int, timeout time.Duration, dependencies ...Dependencies) (*Handler, error) {
	if len(dependencies) > 1 {
		return nil, fmt.Errorf("verifier accepts one dependency bundle")
	}
	var dep Dependencies
	if len(dependencies) > 0 {
		dep = dependencies[0]
	}
	gate := dep.ActivationGate
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if core.CF == nil || core.Store == nil || maxBody <= 0 || timeout <= 0 || timeout >= 5*time.Second {
		return nil, fmt.Errorf("verifier requires CF, delivery, body limit and deadline below the host's 5s deadline")
	}
	if core.FailurePosture == mediation.FailOpen {
		return nil, fmt.Errorf("SHADi sender authorization requires fail_closed")
	}
	core.FailurePosture = mediation.FailClosed
	if gate == nil {
		if c.Activation == nil {
			return nil, fmt.Errorf("SHADi verifier requires a controller activation reference")
		}
		var err error
		gate, err = c.Activation.New()
		if err != nil {
			return nil, err
		}
	}
	if dep.Requests == nil {
		dep.Requests = admission.New(128)
	}
	h := &Handler{config: c, core: core, maxBody: int64(maxBody), timeout: timeout, requests: dep.Requests, gate: gate}
	return h, nil
}

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/evaluate" && r.URL.Path != "/observations" {
		reply(w, http.StatusNotFound, Response{Decision: "deny"})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		reply(w, http.StatusMethodNotAllowed, Response{Decision: "deny"})
		return
	}
	local, ok := h.authenticatedHost(r)
	if !ok {
		reply(w, http.StatusForbidden, Response{Decision: "deny"})
		return
	}
	if !h.requests.TryAcquire() {
		reply(w, http.StatusServiceUnavailable, Response{Decision: "deny"})
		return
	}
	defer h.requests.Release()
	if r.URL.Path == "/observations" {
		h.observe(w, r, local)
		return
	}
	var event Request
	if !h.decode(w, r, &event) {
		return
	}
	if err := event.validate(); err != nil {
		reply(w, http.StatusBadRequest, Response{EvaluationID: event.EvaluationID, Decision: "deny"})
		return
	}
	peer, ok := h.resolve(local, event)
	if !ok {
		reply(w, http.StatusForbidden, Response{EvaluationID: event.EvaluationID, Decision: "deny"})
		return
	}
	in := input(local, peer, event)
	admission, activationErr := runtimegate.Begin(h.gate)
	if activationErr != nil {
		reply(w, http.StatusServiceUnavailable, Response{EvaluationID: event.EvaluationID, Decision: "deny"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	if len(event.DecisionDeadlineMS) != 0 {
		var ms int64
		if err := json.Unmarshal(event.DecisionDeadlineMS, &ms); err != nil || ms <= 0 || string(event.DecisionDeadlineMS) == "null" || !time.UnixMilli(ms).After(time.Now()) {
			reply(w, http.StatusBadRequest, Response{EvaluationID: event.EvaluationID, Decision: "deny"})
			return
		}
		var cancelDeadline context.CancelFunc
		ctx, cancelDeadline = context.WithDeadline(ctx, time.UnixMilli(ms))
		defer cancelDeadline()
	}
	if ctx.Err() != nil {
		reply(w, http.StatusServiceUnavailable, Response{EvaluationID: event.EvaluationID, Decision: "deny"})
		return
	}
	// CF must finish before the host stops reading. Otherwise a classified
	// timeout and its authorization link are lost, so no host observation follows.
	// Reserve part of the existing budget; never extend the caller's deadline.
	deadline, _ := ctx.Deadline()
	reserve := min(time.Until(deadline)/10, 100*time.Millisecond)
	decisionCtx, stopDecision := context.WithDeadline(ctx, deadline.Add(-reserve))
	defer stopDecision()
	started := time.Now()
	var decision mediation.Decision
	var err error
	if !h.allowedRoute(local.LocalAgent, peer.LocalAgent, event) {
		decision, err = h.core.RejectAuthorization(in, errors.New("unregistered route"))
	} else {
		decision, err = h.core.Authorize(decisionCtx, in)
	}
	if err == nil && decisionCtx.Err() != nil {
		decision.Allow, err = false, decisionCtx.Err()
		decision.Record.DegradationReason = "posture=fail_closed trigger=authorization_deadline"
	}
	var activation *runtimegate.State
	if decision.Allow {
		proofErr := admission.Check(h.gate)
		grant := admission.Proof
		if proofErr != nil {
			decision.Allow = false
			err = runtimegate.ErrInactive
			decision.Record.AppliedOutcome = req.OutcomeBlocked
			decision.Record.UpstreamInvocation = req.UpstreamNotCalled
			decision.Record.DegradationReason = "activation_expired_or_replaced"
		} else {
			activation = &grant
		}
	}
	auth := event.authorization()
	auth.LatencyMs = time.Since(started).Milliseconds()
	decision.Record.Authorization = &auth
	if err != nil && decision.Record.DegradationReason == "" {
		decision.Record.DegradationReason = "unsupported_disposition"
	}
	h.record(ctx, decision.Record)
	response := Response{EvaluationID: event.EvaluationID, Decision: "deny", AuthorizationRecordID: decision.Record.ID}
	if event.ApplicationEvidence {
		response.ReturnedDisposition = decision.Record.ReturnedDisposition
		response.DegradationReason = decision.Record.DegradationReason
	}
	if err != nil {
		reply(w, http.StatusServiceUnavailable, response)
		return
	}
	if decision.Allow {
		response.Decision = "allow"
		response.Activation = activation
	}
	reply(w, http.StatusOK, response)
}

func (h *Handler) record(ctx context.Context, record req.Record) {
	if err := h.core.RecordFinal(context.WithoutCancel(ctx), record); err != nil {
		slog.Error("sender audit enqueue failed", "error", err)
	}
}

// Close releases a platform gate watcher when the verifier shuts down.
func (h *Handler) Close() {
	if closer, ok := h.gate.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
}

// Request contains references only. The activity pair belongs to the published
// pre-call activity; the send pair is separate transport correlation.
type Request struct {
	EvaluationID        string `json:"evaluation_id"`
	MessageID           string `json:"message_id"`
	LocalAgent          string `json:"local_agent"`
	DestinationDID      string `json:"destination_did"`
	Protocol            string `json:"protocol,omitempty"`
	Destination         string `json:"destination,omitempty"`
	ToolName            string `json:"tool_name,omitempty"`
	Point               string `json:"point"`
	ApplicationEvidence bool   `json:"application_evidence,omitempty"`
	TraceID             string `json:"trace_id"`
	SpanID              string `json:"span_id"`
	SendTraceID         string `json:"send_trace_id"`
	SendSpanID          string `json:"send_span_id"`
	// SessionID is the Observe session the activity belongs to, as the sender asserts it. It is
	// a pointer for the CE (ADR 0042), optional, and never selects the activity.
	SessionID          string          `json:"session_id,omitempty"`
	EventID            string          `json:"event_id,omitempty"`
	DecisionDeadlineMS json.RawMessage `json:"decision_deadline_ms,omitempty"`
}

type Response struct {
	Activation            *runtimegate.State `json:"activation,omitempty"`
	EvaluationID          string             `json:"evaluation_id"`
	Decision              string             `json:"decision"`
	AuthorizationRecordID string             `json:"authorization_record_id,omitempty"`
	ReturnedDisposition   req.Action         `json:"returned_disposition,omitempty"`
	DegradationReason     string             `json:"degradation_reason,omitempty"`
}

func input(local, peer Host, r Request) mediation.Input {
	in := mediation.Input{Metadata: mediation.Metadata{MASID: local.MASID, SourceAgentID: local.AgentID, DestinationAgentID: peer.AgentID, Protocol: "a2a", Route: local.LocalAgent + "->" + peer.LocalAgent, ItemKind: "a2a.message", OperatingModel: "hosted", Transport: cf.TransportSLIM, Extra: map[string]string{cf.KeyAdapter: cf.AdapterSHADIVerifier, cf.KeyItemKind: cf.ItemKindL9Message, cf.KeySLIMSource: local.SLIMName, cf.KeySLIMDestination: peer.SLIMName}}, TraceID: r.TraceID, SpanID: r.SpanID, ContentType: "application/json"}
	if r.Protocol == "mcp" {
		in.Metadata.Protocol = "mcp"
		in.Metadata.ItemKind = "mcp.tool_call"
		in.Metadata.Route += "/tools/call/" + r.ToolName
		in.Metadata.Extra[cf.KeyItemKind] = cf.ItemKindToolCall
	}
	if r.SessionID != "" {
		in.Metadata.Extra[cf.KeyObserveSessionID] = r.SessionID
	}
	if r.EventID != "" {
		in.Metadata.Extra[cf.KeyObserveEventID] = r.EventID
	}
	return in
}

func (r Request) authorization() req.AuthorizationContext {
	return req.AuthorizationContext{EvaluationID: r.EvaluationID, MessageID: r.MessageID, SendTraceID: r.SendTraceID, SendSpanID: r.SendSpanID}
}

func validPair(t, s string) bool {
	tid, te := trace.TraceIDFromHex(t)
	sid, se := trace.SpanIDFromHex(s)
	return te == nil && se == nil && tid.IsValid() && sid.IsValid() && tid.String() == t && sid.String() == s
}

func (r Request) validate() error {
	for _, id := range []string{r.SessionID, r.EventID} {
		if id != "" && !cf.ValidCorrelationID(id) {
			return errors.New("invalid sender authorization metadata")
		}
	}
	if r.Protocol == "mcp" {
		if r.DestinationDID != "" || !configuration.ValidID(r.Destination) || !configuration.ValidID(r.ToolName) || strings.ContainsAny(r.ToolName, "*?#/") {
			return errors.New("invalid MCP target")
		}
	} else if (r.Protocol != "" && r.Protocol != "a2a") || !configuration.ValidID(r.DestinationDID) || r.Destination != "" || r.ToolName != "" {
		return errors.New("invalid A2A target")
	}
	if r.Point != "sender" || !configuration.ValidID(r.EvaluationID) || !configuration.ValidID(r.MessageID) || !configuration.ValidID(r.LocalAgent) || !validPair(r.TraceID, r.SpanID) || !validPair(r.SendTraceID, r.SendSpanID) || r.TraceID != r.SendTraceID || r.SpanID == r.SendSpanID {
		return errors.New("invalid sender authorization metadata")
	}
	return nil
}

func (h *Handler) authenticatedHost(r *http.Request) (Host, bool) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		return Host{}, false
	}
	var found *Host
	for _, uri := range r.TLS.PeerCertificates[0].URIs {
		for _, host := range h.config.Hosts {
			if uri.String() == host.CertificateURI {
				if found != nil {
					return Host{}, false
				}
				copy := host
				found = &copy
			}
		}
	}
	if found == nil {
		return Host{}, false
	}
	return *found, true
}

func (h *Handler) resolve(local Host, r Request) (Host, bool) {
	if local.LocalAgent != r.LocalAgent {
		return Host{}, false
	}
	for _, peer := range h.config.Hosts {
		matches := peer.DID == r.DestinationDID
		if r.Protocol == "mcp" {
			matches = peer.SLIMName == r.Destination
		}
		if peer.MASID == local.MASID && matches {
			return peer, true
		}
	}
	return Host{}, false
}

func (h *Handler) allowedRoute(source, destination string, request Request) bool {
	protocol := request.Protocol
	if protocol == "" {
		protocol = "a2a"
	}
	for _, route := range h.config.Routes {
		if route.Source == source && route.Destination == destination && route.ProtocolName() == protocol {
			if protocol == "a2a" {
				return true
			}
			for _, tool := range route.Tools {
				if tool == request.ToolName {
					return true
				}
			}
		}
	}
	return false
}

func (h *Handler) decode(w http.ResponseWriter, r *http.Request, value any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, h.maxBody))
	d.DisallowUnknownFields()
	err := d.Decode(value)
	if err == nil {
		err = d.Decode(new(any))
		if err == io.EOF {
			return true
		}
	}
	status := http.StatusBadRequest
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		status = http.StatusRequestEntityTooLarge
	}
	reply(w, status, Response{Decision: "deny"})
	return false
}
