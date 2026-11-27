// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package maslab

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/admission"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// Request contains no candidate content. The authenticated publisher owns evidence.
type Request struct {
	EvaluationID string `json:"evaluation_id"`
	Destination  string `json:"destination"`
	Kind         string `json:"kind"`
	Transport    string `json:"transport"`
	Tool         string `json:"tool,omitempty"`
	TraceID      string `json:"trace_id"`
	SpanID       string `json:"span_id"`
	SendTraceID  string `json:"send_trace_id"`
	SendSpanID   string `json:"send_span_id"`
	SessionID    string `json:"session_id,omitempty"`
	DeadlineMS   int64  `json:"decision_deadline_ms"`
}

type Response struct {
	EvaluationID          string `json:"evaluation_id"`
	Decision              string `json:"decision"`
	AuthorizationRecordID string `json:"authorization_record_id,omitempty"`
}

type Handler struct {
	config   Config
	core     mediation.Service
	timeout  time.Duration
	requests *admission.Semaphore
}

func NewHandler(c Config, core mediation.Service, timeout time.Duration, dependencies ...Dependencies) (*Handler, error) {
	if len(dependencies) > 1 {
		return nil, errors.New("MasLab adapter accepts one dependency bundle")
	}
	var dep Dependencies
	if len(dependencies) == 1 {
		dep = dependencies[0]
	}
	if dep.Requests == nil {
		dep.Requests = admission.New(128)
	}
	c.Identities = slices.Clone(c.Identities)
	c.Routes = slices.Clone(c.Routes)
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if core.CF == nil || core.Store == nil ||
		(core.FailurePosture != "" && core.FailurePosture != mediation.FailClosed) ||
		timeout <= 0 || timeout > time.Minute {
		return nil, errors.New("MasLab adapter requires CF, audit delivery, fail_closed and a bounded timeout")
	}
	core.FailurePosture = mediation.FailClosed
	return &Handler{config: c, core: core, timeout: timeout, requests: dep.Requests}, nil
}

func (h *Handler) identity(r *http.Request) (Identity, bool) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		return Identity{}, false
	}
	uris := r.TLS.VerifiedChains[0][0].URIs
	if len(uris) != 1 {
		return Identity{}, false
	}
	for _, i := range h.config.Identities {
		if i.CertificateURI == uris[0].String() {
			return i, true
		}
	}
	return Identity{}, false
}

func reply(w http.ResponseWriter, code int, r Response) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(r)
}

func validReference(t, s string) bool {
	tid, te := trace.TraceIDFromHex(t)
	sid, se := trace.SpanIDFromHex(s)
	return te == nil && se == nil && tid.IsValid() && sid.IsValid() && tid.String() == t && sid.String() == s
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	deny := Response{Decision: "deny"}
	source, ok := h.identity(r)
	if !ok {
		reply(w, http.StatusForbidden, deny)
		return
	}
	if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
		reply(w, http.StatusOK, Response{Decision: "ready"})
		return
	}
	if r.URL.Path != "/evaluate" {
		reply(w, http.StatusNotFound, deny)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		reply(w, http.StatusMethodNotAllowed, deny)
		return
	}
	if !h.requests.TryAcquire() {
		reply(w, http.StatusServiceUnavailable, deny)
		return
	}
	defer h.requests.Release()
	var in Request
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, deny)
		return
	}
	if err := d.Decode(new(any)); err != io.EOF {
		reply(w, http.StatusBadRequest, deny)
		return
	}
	deny.EvaluationID = in.EvaluationID
	if (in.Transport != cf.TransportHTTP && in.Transport != cf.TransportStdio) || !validOperationTransport(in.Kind, in.Transport) ||
		!validID(in.EvaluationID) ||
		!validReference(in.TraceID, in.SpanID) ||
		!validReference(in.SendTraceID, in.SendSpanID) ||
		(in.TraceID == in.SendTraceID && in.SpanID == in.SendSpanID) ||
		(in.SessionID != "" && !cf.ValidCorrelationID(in.SessionID)) ||
		!time.UnixMilli(in.DeadlineMS).After(time.Now()) {
		reply(w, http.StatusBadRequest, deny)
		return
	}
	route := Route{Source: source.Name, Destination: in.Destination, Kind: in.Kind, Tool: in.Tool, Transport: in.Transport}
	registered := false
	for _, allowed := range h.config.Routes {
		if allowed == route {
			registered = true
			break
		}
	}
	if !registered {
		reply(w, http.StatusForbidden, deny)
		return
	}
	var destination Identity
	for _, i := range h.config.Identities {
		if i.Name == in.Destination {
			destination = i
			break
		}
	}
	// Translate the wire deadline once into the server's monotonic hold budget.
	budget := min(h.timeout, time.Until(time.UnixMilli(in.DeadlineMS)))
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if ctx.Err() != nil || !time.Now().Before(deadline) {
		reply(w, http.StatusServiceUnavailable, deny)
		return
	}
	decisionDeadline := deadline.Add(-min(time.Until(deadline)/10, 100*time.Millisecond))
	decisionCtx, stop := context.WithDeadline(ctx, decisionDeadline)
	defer stop()
	protocol, item := "a2a", cf.ItemKindL9Message
	auditRoute := source.Name + "->" + destination.Name + "/" + in.Kind
	if in.Kind == "tool" {
		protocol, item = "mcp", cf.ItemKindToolCall
		auditRoute = source.Name + "->" + destination.Name + "/tools/call/" + in.Tool
	}
	extra := map[string]string{cf.KeyAdapter: cf.AdapterMasLab}
	if in.SessionID != "" {
		extra[cf.KeyObserveSessionID] = in.SessionID
	}
	started := time.Now()
	decision, err := h.core.Authorize(decisionCtx, mediation.Input{
		Metadata: mediation.Metadata{
			MASID: h.config.MASID, SourceAgentID: source.ID, DestinationAgentID: destination.ID,
			Protocol: protocol, Route: auditRoute,
			ItemKind: item, OperatingModel: "cooperative", Transport: in.Transport, Extra: extra,
		},
		TraceID: in.TraceID, SpanID: in.SpanID, ContentType: "application/json",
	})
	if decisionCtx.Err() != nil || !time.Now().Before(decisionDeadline) {
		decision.Allow = false
		err = context.DeadlineExceeded
		if decisionCtx.Err() != nil {
			err = decisionCtx.Err()
		}
		decision.Record.DegradationReason = "authorization_deadline_or_cancellation"
	}
	decision.Record.Authorization = &req.AuthorizationContext{
		EvaluationID: in.EvaluationID,
		MessageID:    in.EvaluationID,
		SendTraceID:  in.SendTraceID,
		SendSpanID:   in.SendSpanID,
		LatencyMs:    time.Since(started).Milliseconds(),
	}
	if errors.Is(err, mediation.ErrUnsupportedDisposition) && decision.Record.DegradationReason == "" {
		decision.Record.DegradationReason = "unsupported_disposition"
	}
	if recordErr := h.core.RecordFinal(context.WithoutCancel(ctx), decision.Record); recordErr != nil {
		slog.Error("MasLab authorization audit enqueue failed", "error", recordErr)
	}
	deny.AuthorizationRecordID = decision.Record.ID
	if err != nil {
		reply(w, http.StatusServiceUnavailable, deny)
		return
	}
	if ctx.Err() != nil || !time.Now().Before(deadline) {
		reply(w, http.StatusServiceUnavailable, deny)
		return
	}
	if decision.Allow {
		deny.Decision = "allow"
	}
	reply(w, http.StatusOK, deny)
}
