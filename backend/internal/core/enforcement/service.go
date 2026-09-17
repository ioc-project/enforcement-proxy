// Package enforcement provides the v1 client-facing enforcement service.
// It does not mediate or apply traffic.
package enforcement

import (
	"context"
	"errors"
	"fmt"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

var ErrUnsupportedDisposition = errors.New("enforcement: disposition is not implemented in v1")

type Request struct {
	MASID, SourceAgentID, DestinationAgentID, TraceID string
	Extra                                             map[string]string
}

type Service struct{ Client cf.Client }

func (s Service) GetDisposition(ctx context.Context, in Request) (req.Action, error) {
	if s.Client == nil {
		return req.ActionUnspecified, errors.New("enforcement: CF client is required")
	}
	action, err := s.Client.GetDisposition(ctx, cf.Request{MASID: in.MASID, SourceAgentID: in.SourceAgentID, DestinationAgentID: in.DestinationAgentID, TraceID: in.TraceID, Extra: in.Extra})
	if err != nil {
		if errors.Is(err, cf.ErrUnsupportedAction) {
			return req.ActionUnspecified, fmt.Errorf("%w: %v", ErrUnsupportedDisposition, err)
		}
		return req.ActionUnspecified, err
	}
	switch action {
	case req.ActionAllow, req.ActionBlock:
		return action, nil
	default:
		return req.ActionUnspecified, fmt.Errorf("%w: %s", ErrUnsupportedDisposition, action)
	}
}
