// Package agentbridge applies the transport-neutral mediation lifecycle to
// messages that the SLIM AgentBridge has terminated and is about to republish.
package agentbridge

import (
	"context"
	"errors"
	"fmt"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
)

// ErrBlocked is returned to the A2A adapter when CF says that the outbound
// operation must not be sent. The adapter turns it into the structured A2A
// denial visible to the calling agent.
var ErrBlocked = errors.New("agentbridge: blocked by enforcement")

// Relay owns the order of operations for one terminated SLIM message. It has
// no policy logic: CF supplies the disposition through Mediation.
type Relay struct {
	Mediation mediation.Service
}

// Forward evaluates the message before invoking the remote agent. It appends
// a final audit record after applying every terminal outcome, but never lets
// audit delivery gate the enforcement decision or the remote call.
func (r Relay) Forward(ctx context.Context, in mediation.Input, forward func(context.Context) error) error {
	decision, err := r.Mediation.Mediate(ctx, in)
	if err != nil {
		_ = r.Mediation.RecordFinal(ctx, decision.Record)
		return err
	}
	if !decision.Allow {
		_ = r.Mediation.RecordFinal(ctx, decision.Record)
		return ErrBlocked
	}
	if err := forward(ctx); err != nil {
		_ = r.Mediation.RecordFinal(ctx, decision.Record)
		return fmt.Errorf("agentbridge: forward A2A message: %w", err)
	}
	_ = r.Mediation.CompleteUpstream(ctx, decision.Record)
	return nil
}
