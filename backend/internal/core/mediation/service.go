// Package mediation contains the shared, transport-neutral enforcement loop.
package mediation

import (
	"context"
	"errors"
	"fmt"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/google/uuid"
	"time"
)

var ErrUnsupportedDisposition = errors.New("recognized disposition has no content-bearing contract")

type FailurePosture string

const (
	FailurePostureClosed FailurePosture = "fail-closed"
	FailurePostureOpen   FailurePosture = "fail-open"
)

// Attributes are transport-neutral facts that an adapter can observe without
// parsing an L9 or tool-call payload. MetadataProvider is the extension point
// for a future L9/tool-call specification; this foundation does not infer it.
type Attributes struct{ Protocol, Route string }
type Metadata struct {
	MASID, SourceAgentID, DestinationAgentID, ItemKind, OperatingModel string
}
type MetadataProvider interface {
	Resolve(context.Context, Attributes) (Metadata, bool)
}

type Input struct {
	MASID, SourceAgentID, DestinationAgentID, TraceID, Protocol, Route, ItemKind, OperatingModel, ContentType string
	Body                                                                                                      []byte
}
type Service struct {
	CF             cf.Client
	Store          req.Repository
	Capture        req.CapturePolicy
	Now            func() time.Time
	FailurePosture FailurePosture
}
type Decision struct {
	Record req.Record
	Allow  bool
}

func (s Service) Mediate(ctx context.Context, in Input) (Decision, error) {
	if s.CF == nil || s.Store == nil {
		return Decision{}, errors.New("mediation: CF and audit store are required")
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	record := req.Record{ID: uuid.NewString(), RecordedAt: now(), TraceID: in.TraceID, MASID: in.MASID, SourceAgentID: in.SourceAgentID, DestinationAgentID: in.DestinationAgentID, Protocol: in.Protocol, Route: in.Route, ItemKind: in.ItemKind, OperatingModel: in.OperatingModel, SubmittedForm: s.Capture.Capture(in.ContentType, in.Body), UpstreamInvocation: req.UpstreamNotCalled}
	action, err := s.CF.GetDisposition(ctx, cf.Request{MASID: in.MASID, SourceAgentID: in.SourceAgentID, DestinationAgentID: in.DestinationAgentID, TraceID: in.TraceID})
	if err != nil {
		record.AppliedOutcome = req.OutcomeDegraded
		record.DegradationReason = "cf_unavailable"
		if s.FailurePosture == FailurePostureOpen {
			record.UpstreamInvocation = req.UpstreamAttempted
		}
		if saveErr := s.Store.Create(ctx, record); saveErr != nil {
			return Decision{}, fmt.Errorf("mediation: CF failed and audit persistence failed: cf=%w store=%w", err, saveErr)
		}
		if s.FailurePosture == FailurePostureOpen {
			return Decision{Record: record, Allow: true}, nil
		}
		return Decision{Record: record}, fmt.Errorf("mediation: fail closed: %w", err)
	}
	record.ReturnedDisposition = action
	switch action {
	case req.ActionAllow:
		record.AppliedOutcome = req.OutcomeAllowed
		record.UpstreamInvocation = req.UpstreamAttempted
	case req.ActionBlock:
		record.AppliedOutcome = req.OutcomeBlocked
	case req.ActionModify, req.ActionInject:
		// When CF publishes content fields, its adapter extends this branch
		// without changing allow/block semantics. Until then this is a hard,
		// auditable failure rather than an unsafe downgrade.
		record.AppliedOutcome = req.OutcomeUnsupported
		record.DegradationReason = "content_bearing_contract_required"
	default:
		record.AppliedOutcome = req.OutcomeUnsupported
		record.DegradationReason = "unspecified_disposition"
	}
	if err := s.Store.Create(ctx, record); err != nil {
		return Decision{}, fmt.Errorf("mediation: persist pre-application audit record: %w", err)
	}
	if action == req.ActionAllow {
		return Decision{Record: record, Allow: true}, nil
	}
	if action == req.ActionBlock {
		return Decision{Record: record}, nil
	}
	return Decision{Record: record}, fmt.Errorf("%w: %s", ErrUnsupportedDisposition, action)
}
func (s Service) CompleteUpstream(ctx context.Context, record req.Record) error {
	record.UpstreamInvocation = req.UpstreamCompleted
	return s.Store.Update(ctx, record)
}
