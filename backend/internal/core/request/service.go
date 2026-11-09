// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package request

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// AuditService owns proxy-local audit persistence. It accepts metadata only;
// a future traffic adapter may supply content under a separate contract.
type AuditService struct {
	Store Writer
	Now   func() time.Time
}

// AuditInput is the non-content evidence available to internal callers.
type AuditInput struct {
	TraceID, SpanID, MediationItemID, EpisodeURN, MASID, SourceAgentID, DestinationAgentID string
	Protocol, Route, ItemKind, OperatingModel                                              string
	ReturnedDisposition                                                                    Action
	AppliedOutcome                                                                         Outcome
	DispositionReason, DecidingCFIdentity, DegradationReason                               string
}

func (s AuditService) Record(ctx context.Context, in AuditInput) (Record, error) {
	if s.Store == nil {
		return Record{}, errors.New("audit: store is required")
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	record := Record{
		ID:                  uuid.NewString(),
		RecordedAt:          now(),
		TraceID:             in.TraceID,
		SpanID:              in.SpanID,
		MediationItemID:     in.MediationItemID,
		EpisodeURN:          in.EpisodeURN,
		MASID:               in.MASID,
		SourceAgentID:       in.SourceAgentID,
		DestinationAgentID:  in.DestinationAgentID,
		Protocol:            in.Protocol,
		Route:               in.Route,
		ItemKind:            in.ItemKind,
		OperatingModel:      in.OperatingModel,
		ReturnedDisposition: in.ReturnedDisposition,
		AppliedOutcome:      in.AppliedOutcome,
		DispositionReason:   in.DispositionReason,
		DecidingCFIdentity:  in.DecidingCFIdentity,
		DegradationReason:   in.DegradationReason,
		UpstreamInvocation:  UpstreamNotCalled,
	}
	if err := s.Store.Create(ctx, record); err != nil {
		return Record{}, err
	}
	return record, nil
}
