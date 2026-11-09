// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package mediation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

// Boundary is shared per loaded Envoy configuration. Admission bounds aggregate
// snapshot memory, not just concurrent OTLP requests. AgentBridge does not use it.
type Boundary struct {
	Publisher                                 activity.Publisher
	HoldBudget, ExportBudget, DecisionReserve time.Duration
	slots                                     chan struct{}
}

func NewBoundary(p activity.Publisher, hold, export, reserve time.Duration, concurrent int) (*Boundary, error) {
	if p == nil || hold <= 0 || export <= 0 || reserve <= 0 || export+reserve > hold || concurrent <= 0 {
		return nil, fmt.Errorf("invalid boundary publisher, budgets or concurrency")
	}
	return &Boundary{Publisher: p, HoldBudget: hold, ExportBudget: export, DecisionReserve: reserve, slots: make(chan struct{}, concurrent)}, nil
}
func (b *Boundary) Acquire() (func(), bool) {
	select {
	case b.slots <- struct{}{}:
		return func() { <-b.slots }, true
	default:
		return nil, false
	}
}

func (b *Boundary) Mediate(ctx context.Context, s Service, in Input, snapshot activity.Snapshot, parent string) (Decision, error) {
	// A transport wrapper is not activity evidence, including rejection paths.
	in.SpanID = ""
	if in.BodyTruncated || !bytes.Equal(in.Body, snapshot.Body) || snapshot.MASID != in.Metadata.MASID || snapshot.Source != in.Metadata.SourceAgentID || snapshot.Destination != in.Metadata.DestinationAgentID || snapshot.MASID == "" || snapshot.Source == "" || snapshot.Destination == "" {
		return s.Reject(in, errors.New("incomplete or conflicting boundary snapshot"))
	}
	if err := ctx.Err(); err != nil {
		return s.Reject(in, err)
	}
	exportBudget := b.ExportBudget
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline) - b.DecisionReserve
		if remaining <= 0 {
			return s.Reject(in, errors.New("no decision budget after snapshot"))
		}
		if remaining < exportBudget {
			exportBudget = remaining
		}
	}
	exportCtx, cancel := context.WithTimeout(ctx, exportBudget)
	started := time.Now()
	ref, err := b.Publisher.Publish(exportCtx, snapshot, parent)
	exportErr := err
	exportDuration := time.Since(started)
	cancel()
	if ref.TraceID != "" && ref.SpanID != "" {
		in.TraceID, in.SpanID = ref.TraceID, ref.SpanID
	} else {
		in.SpanID = ""
	}
	var decision Decision
	if err == nil {
		decision, err = s.Mediate(ctx, in)
	} else {
		decision.Record = s.newRecord(in)
		decision.Record.AppliedOutcome = req.OutcomeDegraded
		decision.Record.DegradationReason = "stage=activity_export trigger=invalid_evidence"
		if !errors.Is(err, context.Canceled) && (errors.Is(err, activity.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded)) {
			decision.Record.DegradationReason = "stage=activity_export posture=" + string(s.failurePosture()) + " trigger=unavailable"
			if s.failurePosture() == FailOpen && !errors.Is(ctx.Err(), context.Canceled) {
				decision.Allow = true
				decision.Record.UpstreamInvocation = req.UpstreamAttempted
				err = nil
			}
		}
		if err != nil {
			err = fmt.Errorf("boundary publication: %w", err)
		}
	}
	decision.Record.BoundaryEvidence = map[string]string{"producer": "envoy_boundary", "profile": "ioc.proposed_activity.v1", "transport_traceparent": parent, "export_duration_ms": fmt.Sprint(exportDuration.Milliseconds()), "export_outcome": "accepted"}
	if ref.TraceID == "" || ref.SpanID == "" {
		decision.Record.BoundaryEvidence["activity_reference"] = "unavailable"
	}
	if exportErr != nil {
		decision.Record.BoundaryEvidence["export_outcome"] = "failed"
	}
	return decision, err
}
