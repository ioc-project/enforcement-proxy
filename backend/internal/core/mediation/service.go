// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package mediation owns the transport-neutral CF decision and proxy-local
// audit lifecycle for one already-resolved HTTP item.
package mediation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

var ErrUnsupportedDisposition = errors.New("mediation: disposition is not implemented")

// ErrInvalidInput is a local admission/configuration failure, never a CF outage.
var ErrInvalidInput = errors.New("mediation: invalid input")

type Store interface {
	Create(context.Context, req.Record) error
}

type Metadata struct {
	Direction                                 req.Direction // Unset for ordinary request mediation.
	MASID, SourceAgentID, DestinationAgentID  string
	Protocol, Route, ItemKind, OperatingModel string
	// Transport is the registered ioc.transport value for the carrier this item
	// arrived on. Required on every submit from every flavor (ADR 0031).
	Transport string
	// Extra carries any further registered keys the adapter resolves, such as
	// Observe correlation. Keys not in the contract registry are refused by the CF
	// client rather than dropped.
	Extra map[string]string
}

// EnforcementExtra builds the registered `extra` envelope for the submit.
// Adapter-supplied keys are merged first so the transport discriminator the
// core owns cannot be overridden by one. Empty values are omitted: a key
// present but blank tells a CE less than an absent one.
func (m Metadata) EnforcementExtra() map[string]string {
	extra := make(map[string]string, len(m.Extra)+1)
	for key, value := range m.Extra {
		if value != "" {
			extra[key] = value
		}
	}
	if m.Transport != "" {
		extra[cf.KeyTransport] = m.Transport
	}
	// Canonical route kinds also describe the CF item. Protocol-specific audit
	// labels (a2a.message, mcp.tool_call) keep their adapter's explicit mapping.
	if m.ItemKind == cf.ItemKindL9Message || m.ItemKind == cf.ItemKindToolCall {
		extra[cf.KeyItemKind] = m.ItemKind
	}
	if len(extra) == 0 {
		return nil
	}
	return extra
}

type Input struct {
	Metadata          Metadata
	TraceID           string
	SpanID            string
	ContentType       string
	Body              []byte
	BodyTruncated     bool
	OriginalBodyBytes int64
}

type FailurePosture string

const (
	FailClosed FailurePosture = "fail_closed"
	FailOpen   FailurePosture = "fail_open"
)

type Decision struct {
	Allow  bool
	Record req.Record
}

type Service struct {
	CF             cf.Client
	Store          Store
	Capture        CapturePolicy
	FailurePosture FailurePosture
	Now            func() time.Time
}

func (s Service) Mediate(ctx context.Context, in Input) (Decision, error) {
	decision, err := s.Authorize(ctx, in)
	return prepareApplication(decision, err), err
}

// Authorize selects a disposition without asserting that a remote adapter
// applied it. Both hosted sender gates and the Envoy lifecycle share this path.
func (s Service) Authorize(ctx context.Context, in Input) (decision Decision, resultErr error) {
	if s.CF == nil {
		return Decision{}, errors.New("mediation: CF client is required")
	}
	if s.Store == nil {
		return Decision{}, errors.New("mediation: audit store is required")
	}
	record := s.newRecord(in)
	logger := slog.Default().With("audit_record_id", record.ID, "protocol", in.Metadata.Protocol, "trace_id", in.TraceID, "span_id", in.SpanID, "mas_id", in.Metadata.MASID, "source_agent_id", in.Metadata.SourceAgentID, "destination_agent_id", in.Metadata.DestinationAgentID)
	started := time.Now()
	logger.InfoContext(ctx, "Enforcement authorization started", "stage", "enforcement.start", "failure_posture", s.failurePosture())
	defer func() {
		level := slog.LevelInfo
		if resultErr != nil || decision.Record.DegradationReason != "" {
			level = slog.LevelWarn
		}
		logger.Log(ctx, level, "Enforcement authorization completed", "stage", "enforcement.authorized", "duration_ms", time.Since(started).Milliseconds(), "permitted", decision.Allow, "returned_disposition", decision.Record.ReturnedDisposition, "degradation_reason", decision.Record.DegradationReason, "failure_posture", s.failurePosture(), "error_code", status.Code(resultErr).String())
	}()
	if err := validateActivity(in); err != nil {
		return rejectRecord(record, err)
	}
	action, err := s.CF.GetDisposition(ctx, cf.Request{MASID: in.Metadata.MASID, SourceAgentID: in.Metadata.SourceAgentID, DestinationAgentID: in.Metadata.DestinationAgentID, TraceID: in.TraceID, SpanID: in.SpanID, Protocol: in.Metadata.Protocol, Direction: *record.Direction, Extra: record.Extra})
	if err != nil {
		if errors.Is(err, cf.ErrInvalidExtra) || errors.Is(err, cf.ErrUnregisteredExtraKey) {
			return rejectRecord(record, err)
		}
		if errors.Is(err, cf.ErrUnsupportedAction) {
			return s.unsupported(record, err)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			record.DegradationReason = "canceled_before_upstream"
			return Decision{Record: record}, fmt.Errorf("mediation: get CF disposition: %w", context.Canceled)
		}
		record.DegradationReason = "posture=" + string(s.failurePosture()) + " trigger=" + degradationTrigger(err)
		if s.failurePosture() == FailOpen && (status.Code(err) == codes.Unavailable || status.Code(err) == codes.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded)) {
			return Decision{Allow: true, Record: record}, nil
		}
		return Decision{Record: record}, fmt.Errorf("mediation: get CF disposition: %w", err)
	}

	record.ReturnedDisposition = action
	switch action {
	case req.ActionAllow:
		return Decision{Allow: true, Record: record}, nil
	case req.ActionBlock:
		return Decision{Record: record}, nil
	default:
		return s.unsupported(record, nil)
	}
}

// Preserve the existing in-process adapter contract. Its finalizer still
// replaces provisional invocation evidence on cancellation or transport errors.
func prepareApplication(decision Decision, err error) Decision {
	if decision.Record.ID == "" {
		return decision
	}
	decision.Record.UpstreamInvocation = req.UpstreamNotCalled
	switch {
	case errors.Is(err, ErrUnsupportedDisposition):
		decision.Record.AppliedOutcome = req.OutcomeUnsupported
	case err != nil || decision.Record.DegradationReason != "":
		decision.Record.AppliedOutcome = req.OutcomeDegraded
	case decision.Record.ReturnedDisposition == req.ActionBlock:
		decision.Record.AppliedOutcome = req.OutcomeBlocked
	default:
		decision.Record.AppliedOutcome = req.OutcomeAllowed
	}
	if decision.Allow {
		decision.Record.UpstreamInvocation = req.UpstreamAttempted
	}
	return decision
}

// Reject prepares local rejection evidence without calling CF. The adapter
// records it after applying the denial, using the same lifecycle as Mediate.
func (s Service) Reject(in Input, cause error) (Decision, error) {
	decision, err := s.RejectAuthorization(in, cause)
	return prepareApplication(decision, err), err
}

func (s Service) RejectAuthorization(in Input, cause error) (Decision, error) {
	return rejectRecord(s.newRecord(in), cause)
}

func rejectRecord(record req.Record, cause error) (Decision, error) {
	record.DegradationReason = "local_validation"
	return Decision{Record: record}, fmt.Errorf("%w: %w", ErrInvalidInput, cause)
}

func (s Service) newRecord(in Input) req.Record {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	extra := in.Metadata.EnforcementExtra()
	direction := in.Metadata.Direction
	if direction == 0 {
		direction = req.DirectionRequest
	}
	var destinationID *string
	if in.Metadata.DestinationAgentID != "" {
		destinationID = new(in.Metadata.DestinationAgentID)
	}
	return req.Record{
		DestinationID:       destinationID,
		Direction:           &direction,
		ID:                  uuid.NewString(),
		RecordedAt:          now(),
		TraceID:             in.TraceID,
		SpanID:              in.SpanID,
		MASID:               in.Metadata.MASID,
		SourceAgentID:       in.Metadata.SourceAgentID,
		DestinationAgentID:  in.Metadata.DestinationAgentID,
		Protocol:            in.Metadata.Protocol,
		Route:               in.Metadata.Route,
		ItemKind:            in.Metadata.ItemKind,
		OperatingModel:      in.Metadata.OperatingModel,
		Extra:               extra,
		SubmittedForm:       s.Capture.CaptureObserved(in.ContentType, in.Body, observedBodyBytes(in), in.BodyTruncated),
		ReturnedDisposition: req.ActionUnspecified,
		AppliedOutcome:      req.OutcomeUnspecified,
		UpstreamInvocation:  req.UpstreamUnspecified,
	}
}

func (s Service) failurePosture() FailurePosture {
	switch s.FailurePosture {
	case FailOpen:
		return FailOpen
	case FailClosed, "":
		return FailClosed
	default:
		slog.Warn("mediation: unrecognized FailurePosture; defaulting to fail-closed", "configured", s.FailurePosture)
		return FailClosed
	}
}

func observedBodyBytes(in Input) int64 {
	if in.OriginalBodyBytes > 0 {
		return in.OriginalBodyBytes
	}
	return int64(len(in.Body))
}

func degradationTrigger(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded {
		return "cf_timeout"
	}
	switch status.Code(err) {
	case codes.Unavailable:
		return "cf_unreachable"
	case codes.NotFound:
		return "cf_reference_unresolved"
	default:
		return "cf_error"
	}
}

func (s Service) unsupported(record req.Record, cause error) (Decision, error) {
	if cause != nil {
		record.DegradationReason = cause.Error()
	}
	if cause != nil {
		return Decision{Record: record}, fmt.Errorf("%w: %v", ErrUnsupportedDisposition, cause)
	}
	return Decision{Record: record}, fmt.Errorf("%w: %s", ErrUnsupportedDisposition, record.ReturnedDisposition)
}

// RecordFinal hands final evidence to the delivery queue after the transport has
// applied the disposition. Delivery must never block apply.
func (s Service) RecordFinal(ctx context.Context, record req.Record) error {
	if s.Store == nil {
		return errors.New("mediation: audit store is required")
	}
	if err := s.Store.Create(ctx, record); err != nil {
		return fmt.Errorf("mediation: append final record: %w", err)
	}
	return nil
}

func (s Service) CompleteUpstream(ctx context.Context, record req.Record) error {
	record.UpstreamInvocation = req.UpstreamCompleted
	return s.RecordFinal(ctx, record)
}
