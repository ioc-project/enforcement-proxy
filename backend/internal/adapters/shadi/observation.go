// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type ObservationRequest struct {
	Request
	RecordID              string            `json:"record_id"`
	AuthorizationRecordID string            `json:"authorization_record_id"`
	StartedAt             time.Time         `json:"started_at"`
	CompletedAt           time.Time         `json:"completed_at"`
	LatencyMs             int64             `json:"latency_ms"`
	Response              *string           `json:"response"`
	ResponseTruncated     bool              `json:"response_truncated"`
	OriginalResponseBytes int64             `json:"original_response_bytes"`
	ErrorCode             string            `json:"error_code"`
	ReturnedDisposition   req.Action        `json:"returned_disposition,omitempty"`
	AppliedOutcome        req.Outcome       `json:"applied_outcome,omitempty"`
	UpstreamInvocation    req.UpstreamState `json:"upstream_invocation,omitempty"`
	DegradationReason     string            `json:"degradation_reason,omitempty"`
}

func (h *Handler) observe(w http.ResponseWriter, r *http.Request, local Host) {
	var event ObservationRequest
	if !h.decode(w, r, &event) {
		return
	}
	if err := event.Request.validate(); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "invalid observation"})
		return
	}
	peer, ok := h.resolve(local, event.Request)
	if !ok || !h.allowedRoute(local.LocalAgent, peer.LocalAgent, event.Request) {
		reply(w, http.StatusForbidden, map[string]string{"error": "unregistered observation route"})
		return
	}
	id, err := uuid.Parse(event.RecordID)
	if err != nil || id.String() != event.RecordID || event.OriginalResponseBytes < 0 || (event.Response != nil && event.OriginalResponseBytes < int64(len(*event.Response))) {
		reply(w, http.StatusBadRequest, map[string]string{"error": "invalid observation"})
		return
	}
	in := input(local, peer, event.Request)
	record := req.Record{ID: event.RecordID, RecordedAt: event.CompletedAt, TraceID: in.TraceID, SpanID: in.SpanID, MASID: local.MASID, SourceAgentID: local.AgentID, DestinationAgentID: peer.AgentID, Protocol: in.Metadata.Protocol, Route: in.Metadata.Route, ItemKind: in.Metadata.ItemKind, OperatingModel: in.Metadata.OperatingModel, SubmittedForm: req.CapturedForm{ContentType: "application/json"}, ReturnedDisposition: req.ActionUnspecified, AppliedOutcome: req.OutcomeUnspecified, UpstreamInvocation: req.UpstreamUnspecified}
	observation := &req.ResponseObservation{AuthorizationRecordID: event.AuthorizationRecordID, Authorization: event.authorization(), StartedAt: event.StartedAt, CompletedAt: event.CompletedAt, LatencyMs: event.LatencyMs, ErrorCode: event.ErrorCode}
	if event.Response != nil {
		capture := h.core.Capture.CaptureObserved("text/plain", []byte(*event.Response), event.OriginalResponseBytes, event.ResponseTruncated)
		observation.ResponseForm = &capture
	}
	if event.AppliedOutcome != "" {
		if (event.ReturnedDisposition != req.ActionAllow && event.ReturnedDisposition != req.ActionBlock && event.ReturnedDisposition != req.ActionUnspecified && event.ReturnedDisposition != req.ActionModify && event.ReturnedDisposition != req.ActionInject) ||
			(event.AppliedOutcome != req.OutcomeAllowed && event.AppliedOutcome != req.OutcomeBlocked && event.AppliedOutcome != req.OutcomeDegraded && event.AppliedOutcome != req.OutcomeUnsupported) ||
			(event.UpstreamInvocation != req.UpstreamNotCalled && event.UpstreamInvocation != req.UpstreamAttempted && event.UpstreamInvocation != req.UpstreamCompleted) {
			reply(w, http.StatusBadRequest, map[string]string{"error": "unknown application state"})
			return
		}
		record.ReturnedDisposition = event.ReturnedDisposition
		record.AppliedOutcome = event.AppliedOutcome
		record.UpstreamInvocation = event.UpstreamInvocation
		record.DegradationReason = event.DegradationReason
	} else if event.ReturnedDisposition != "" || event.UpstreamInvocation != "" || event.DegradationReason != "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "incomplete application evidence"})
		return
	}
	record.ResponseObservation = observation
	record.Extra = in.Metadata.Extra
	record.Extra[cf.KeyTransport] = cf.TransportSLIM
	if _, err := auditcodec.Validate(record); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "invalid observation"})
		return
	}
	h.record(r.Context(), record)
	// Delivery is best effort, as for Envoy; this is not a persistence receipt.
	reply(w, http.StatusAccepted, map[string]string{"record_id": record.ID})
}
