// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/activitycontext"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

// Inspect carrier presence only after the existing parser has accepted it.
// This describes provenance without adding or changing validation rules.
func contextSource(profile string, body []byte, err error) string {
	if err != nil {
		return "invalid"
	}
	switch profile {
	case "a2a_observe":
		_, rest, _ := activitycontext.JSONPath(json.RawMessage(body), []string{"message", "metadata", "observe", "traceparent"})
		_, rpc, _ := activitycontext.JSONPath(json.RawMessage(body), []string{"params", "metadata", "observe", "traceparent"})
		if rest && rpc {
			return "message.metadata.observe.traceparent+params.metadata.observe.traceparent"
		}
		if rest {
			return "message.metadata.observe.traceparent"
		}
		return "params.metadata.observe.traceparent"
	case "mcp_observe":
		_, present, _ := activitycontext.JSONPath(json.RawMessage(body), []string{"params", "_meta", "traceparent"})
		if present {
			return "params._meta.traceparent"
		}
	}
	return "http.traceparent"
}

// Called after the terminal Envoy callback, independently of best-effort audit
// persistence. Continue means release to the router, not upstream completion.
func logApplication(record req.Record, operation string, status int) {
	if operation == "canceled" {
		slog.Warn("Enforcement canceled before application", "stage", "enforcement.canceled", "adapter", "envoy", "audit_record_id", record.ID, "trace_id", record.TraceID, "span_id", record.SpanID, "mas_id", record.MASID, "source_agent_id", record.SourceAgentID, "destination_agent_id", record.DestinationAgentID, "operation", operation, "outcome", "CANCELED", "returned_disposition", record.ReturnedDisposition, "upstream_invocation", req.UpstreamNotCalled)
		return
	}
	outcome := "DEGRADED"
	level := slog.LevelWarn
	switch record.AppliedOutcome {
	case req.OutcomeAllowed:
		outcome, level = "ALLOW", slog.LevelInfo
	case req.OutcomeBlocked:
		outcome, level = "DENY", slog.LevelInfo
	case req.OutcomeUnsupported:
		outcome = "UNSUPPORTED"
	}
	logger := slog.Default().With("adapter", "envoy", "audit_record_id", record.ID, "trace_id", record.TraceID, "span_id", record.SpanID, "mas_id", record.MASID, "source_agent_id", record.SourceAgentID, "destination_agent_id", record.DestinationAgentID, "protocol", record.Protocol, "route", record.Route)
	logger.Log(context.Background(), level, "Enforcement action applied", "stage", "enforcement.applied", "operation", operation, "http_status", status, "outcome", outcome, "returned_disposition", record.ReturnedDisposition, "applied_outcome", record.AppliedOutcome, "degradation_reason", record.DegradationReason, "upstream_invocation", record.UpstreamInvocation)
}
