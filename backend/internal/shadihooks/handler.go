package shadihooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// Request mirrors the pinned SHADi MediationRequest, not an agent-facing API.
type Request struct {
	EvaluationID      string  `json:"evaluation_id"`
	Point             string  `json:"point"`
	MessageID         string  `json:"message_id"`
	TaskID            *string `json:"task_id"`
	CorrelationID     *string `json:"correlation_id"`
	LocalAgent        string  `json:"local_agent"`
	Peer              *string `json:"peer"`
	VerifiedSenderDID *string `json:"verified_sender_did"`
	Payload           *string `json:"payload"`
}

type Response struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

type Handler struct {
	config  Config
	core    mediation.Service
	maxBody int64
	timeout time.Duration
}

func NewHandler(c Config, core mediation.Service, maxBody int, timeout time.Duration) (*Handler, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if core.CF == nil || core.Store == nil || maxBody <= 0 || timeout <= 0 || timeout >= 5*time.Second {
		return nil, fmt.Errorf("hook requires CF, journal, positive body limit and deadline below SHADi's 5s deadline")
	}
	if core.FailurePosture == mediation.FailOpen {
		return nil, fmt.Errorf("SHADi gates require fail_closed")
	}
	core.FailurePosture = mediation.FailClosed
	return &Handler{config: c, core: core, maxBody: int64(maxBody), timeout: timeout}, nil
}

func reply(w http.ResponseWriter, status int, response Response) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	deny := func(status int, reason string) { reply(w, status, Response{Decision: "deny", Reason: reason}) }
	if r.URL.Path != "/evaluate" {
		deny(http.StatusNotFound, "unknown endpoint")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		deny(http.StatusMethodNotAllowed, "POST required")
		return
	}
	local, ok := h.authenticatedBridge(r)
	if !ok {
		deny(http.StatusForbidden, "unregistered bridge identity")
		return
	}
	var event Request
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, h.maxBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&event); err != nil {
		denyDecode(w, err)
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		denyDecode(w, err)
		return
	}
	if err := event.validate(); err != nil {
		deny(http.StatusBadRequest, err.Error())
		return
	}
	if event.LocalAgent != local.LocalAgent {
		deny(http.StatusForbidden, "local identity mismatch")
		return
	}
	source, destination, err := h.resolve(local, event)
	if err != nil {
		deny(http.StatusForbidden, "unregistered peer identity")
		return
	}
	in := mediation.Input{Metadata: mediation.Metadata{
		MASID: local.MASID, SourceAgentID: source.AgentID, DestinationAgentID: destination.AgentID,
		Protocol: "a2a", Route: source.LocalAgent + "->" + destination.LocalAgent, ItemKind: "a2a.message", OperatingModel: "hosted",
		Transport: cf.TransportSLIM, Extra: map[string]string{cf.KeyAdapter: cf.AdapterSHADIHooks, cf.KeyItemKind: cf.ItemKindL9Message, cf.KeySHADIPoint: event.Point, cf.KeySLIMSource: source.SLIMName, cf.KeySLIMDestination: destination.SLIMName},
	}, TraceID: *event.CorrelationID, ContentType: "text/plain"}
	if event.Payload != nil {
		in.Body = []byte(*event.Payload)
	}
	// The trusted SHADi host carries the protected activity's full traceparent
	// through correlation_id; a workflow trace alone cannot locate OXP evidence.
	in.TraceID, in.SpanID, err = mediation.ActivityReference(r.Context(), map[string]any{"traceparent": *event.CorrelationID})
	if err != nil {
		deny(http.StatusBadRequest, "invalid activity reference")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	var decision mediation.Decision
	if !h.allowedRoute(source.LocalAgent, destination.LocalAgent) {
		decision, err = h.core.Reject(in, errors.New("route is not registered"))
	} else {
		decision, err = h.core.Mediate(ctx, in)
	}
	if err == nil && ctx.Err() != nil {
		decision.Allow = false
		err = ctx.Err()
		decision.Record.DegradationReason = "posture=fail_closed trigger=hook_deadline"
	}
	// A remote hook authorizes; it cannot attest whether the endpoint applied it.
	decision.Record.Authorization = &req.AuthorizationContext{Point: event.Point, EvaluationID: event.EvaluationID, MessageID: event.MessageID}
	decision.Record.AppliedOutcome = req.OutcomeUnspecified
	decision.Record.UpstreamInvocation = req.UpstreamUnspecified
	if err != nil && decision.Record.DegradationReason == "" {
		decision.Record.DegradationReason = "unsupported_disposition"
	}
	if journalErr := h.core.RecordFinal(context.WithoutCancel(ctx), decision.Record); journalErr != nil {
		slog.Error("hook journal enqueue failed", "error", journalErr)
	}
	slog.Info("hook evaluated", "point", event.Point, "trace_id", in.TraceID, "evaluation_id", event.EvaluationID, "disposition", decision.Record.ReturnedDisposition, "allow", err == nil && decision.Allow)
	if err != nil {
		deny(http.StatusServiceUnavailable, "authorization unavailable")
		return
	}
	if !decision.Allow {
		deny(http.StatusOK, "blocked by Cognition Fabric")
		return
	}
	reply(w, http.StatusOK, Response{Decision: "allow"})
}

func denyDecode(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	status := http.StatusBadRequest
	if errors.As(err, &tooLarge) {
		status = http.StatusRequestEntityTooLarge
	}
	reply(w, status, Response{Decision: "deny", Reason: "invalid hook request"})
}

func (r Request) validate() error {
	if r.Point != "sender" && r.Point != "receiver" {
		return errors.New("invalid hook point")
	}
	if r.MessageID == "" || len(r.MessageID) > 256 || r.EvaluationID != r.Point+"-"+r.MessageID {
		return errors.New("invalid evaluation identity")
	}
	if r.CorrelationID == nil {
		return errors.New("correlation_id must carry the activity traceparent")
	}
	if _, _, err := mediation.ActivityReference(context.Background(), map[string]any{"traceparent": *r.CorrelationID}); err != nil {
		return errors.New("invalid activity correlation_id")
	}
	if r.Peer == nil || *r.Peer == "" {
		return errors.New("peer is required")
	}
	if r.Point == "sender" && (r.Payload != nil || r.VerifiedSenderDID != nil) {
		return errors.New("sender gate must contain metadata only")
	}
	if r.Point == "receiver" && (r.Payload == nil || r.VerifiedSenderDID == nil || *r.VerifiedSenderDID != *r.Peer) {
		return errors.New("receiver requires verified sender and plaintext")
	}
	return nil
}

func (h *Handler) authenticatedBridge(r *http.Request) (Bridge, bool) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		return Bridge{}, false
	}
	var found *Bridge
	for _, uri := range r.TLS.PeerCertificates[0].URIs {
		for _, b := range h.config.Bridges {
			if uri.String() == b.CertificateURI {
				if found != nil {
					return Bridge{}, false
				}
				copy := b
				found = &copy
			}
		}
	}
	if found == nil {
		return Bridge{}, false
	}
	return *found, true
}

func (h *Handler) resolve(local Bridge, r Request) (Bridge, Bridge, error) {
	for _, b := range h.config.Bridges {
		if b.MASID != local.MASID || b.DID != *r.Peer {
			continue
		}
		if r.Point == "sender" {
			return local, b, nil
		}
		return b, local, nil
	}
	return Bridge{}, Bridge{}, errors.New("unknown peer")
}

func (h *Handler) allowedRoute(source, destination string) bool {
	for _, r := range h.config.Routes {
		if r.Source == source && r.Destination == destination {
			return true
		}
	}
	return false
}
