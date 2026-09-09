// Package mediation owns the transport-neutral CF decision and proxy-local
// audit lifecycle for one already-resolved HTTP item.
package mediation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

var ErrUnsupportedDisposition = errors.New("mediation: disposition is not implemented")

type Store interface {
	Create(context.Context, req.Record) error
}

type Metadata struct {
	MASID, SourceAgentID, DestinationAgentID  string
	Protocol, Route, ItemKind, OperatingModel string
}

type Input struct {
	Metadata          Metadata
	TraceID           string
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
	Allow           bool
	Record          req.Record
	RecordPersisted bool
}

type Service struct {
	CF             cf.Client
	Store          Store
	Capture        CapturePolicy
	FailurePosture FailurePosture
	Now            func() time.Time
}

func (s Service) Mediate(ctx context.Context, in Input) (Decision, error) {
	if s.CF == nil {
		return Decision{}, errors.New("mediation: CF client is required")
	}
	if s.Store == nil {
		return Decision{}, errors.New("mediation: audit store is required")
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	record := req.Record{
		ID:                  uuid.NewString(),
		RecordedAt:          now(),
		TraceID:             in.TraceID,
		MASID:               in.Metadata.MASID,
		SourceAgentID:       in.Metadata.SourceAgentID,
		DestinationAgentID:  in.Metadata.DestinationAgentID,
		Protocol:            in.Metadata.Protocol,
		Route:               in.Metadata.Route,
		ItemKind:            in.Metadata.ItemKind,
		OperatingModel:      in.Metadata.OperatingModel,
		SubmittedForm:       s.Capture.CaptureObserved(in.ContentType, in.Body, observedBodyBytes(in), in.BodyTruncated),
		ReturnedDisposition: req.ActionUnspecified,
		AppliedOutcome:      req.OutcomeUnspecified,
		UpstreamInvocation:  req.UpstreamNotCalled,
	}
	action, err := s.CF.GetDisposition(ctx, cf.Request{MASID: in.Metadata.MASID, SourceAgentID: in.Metadata.SourceAgentID, DestinationAgentID: in.Metadata.DestinationAgentID, TraceID: in.TraceID})
	if err != nil {
		if errors.Is(err, cf.ErrUnsupportedAction) {
			return s.unsupported(ctx, record, err)
		}
		record.AppliedOutcome = req.OutcomeDegraded
		record.DegradationReason = "posture=" + string(s.failurePosture()) + " trigger=" + degradationTrigger(err)
		if s.failurePosture() == FailOpen {
			record.UpstreamInvocation = req.UpstreamAttempted
			if saveErr := s.Store.Create(ctx, record); saveErr != nil {
				return Decision{}, fmt.Errorf("mediation: CF failed and audit append failed: cf=%w store=%w", err, saveErr)
			}
			return Decision{Allow: true, Record: record, RecordPersisted: true}, nil
		}
		if saveErr := s.Store.Create(ctx, record); saveErr != nil {
			return Decision{}, fmt.Errorf("mediation: CF failed and audit append failed: cf=%w store=%w", err, saveErr)
		}
		return Decision{Record: record}, fmt.Errorf("mediation: get CF disposition: %w", err)
	}

	record.ReturnedDisposition = action
	switch action {
	case req.ActionAllow:
		record.AppliedOutcome = req.OutcomeAllowed
		record.UpstreamInvocation = req.UpstreamAttempted
		return Decision{Allow: true, Record: record}, nil
	case req.ActionBlock:
		record.AppliedOutcome = req.OutcomeBlocked
		if err := s.Store.Create(ctx, record); err != nil {
			return Decision{}, fmt.Errorf("mediation: append block record: %w", err)
		}
		return Decision{Record: record}, nil
	default:
		return s.unsupported(ctx, record, nil)
	}
}

func (s Service) failurePosture() FailurePosture {
	if s.FailurePosture == FailOpen {
		return FailOpen
	}
	return FailClosed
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

func (s Service) unsupported(ctx context.Context, record req.Record, cause error) (Decision, error) {
	record.AppliedOutcome = req.OutcomeUnsupported
	if cause != nil {
		record.DegradationReason = cause.Error()
	}
	if err := s.Store.Create(ctx, record); err != nil {
		return Decision{}, fmt.Errorf("mediation: append unsupported disposition: %w", err)
	}
	if cause != nil {
		return Decision{Record: record}, fmt.Errorf("%w: %v", ErrUnsupportedDisposition, cause)
	}
	return Decision{Record: record}, fmt.Errorf("%w: %s", ErrUnsupportedDisposition, record.ReturnedDisposition)
}

func (s Service) CompleteUpstream(ctx context.Context, record req.Record) error {
	if s.Store == nil {
		return errors.New("mediation: audit store is required")
	}
	record.UpstreamInvocation = req.UpstreamCompleted
	if err := s.Store.Create(ctx, record); err != nil {
		return fmt.Errorf("mediation: append upstream completion: %w", err)
	}
	return nil
}
