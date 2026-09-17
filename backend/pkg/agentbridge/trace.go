//go:build slim

package agentbridge

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"

	"github.com/agntcy/slim-bindings-go/slimrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// correlate preserves transport trace context; A2A message IDs are not trace IDs.
// This propagates identity only: it creates no spans and exports no traces.
func correlate(ctx context.Context) (context.Context, string, error) {
	incoming, _ := slimrpc.MetadataFromContext(ctx)
	carrier := propagation.MapCarrier(maps.Clone(incoming))
	if carrier == nil {
		carrier = propagation.MapCarrier{}
	}
	propagator := propagation.TraceContext{}
	extracted := propagator.Extract(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), carrier)
	sc := trace.SpanContextFromContext(extracted)
	if !sc.IsValid() {
		var traceID trace.TraceID
		var spanID trace.SpanID
		if _, err := rand.Read(traceID[:]); err != nil {
			return nil, "", fmt.Errorf("generate trace ID: %w", err)
		}
		if _, err := rand.Read(spanID[:]); err != nil {
			return nil, "", fmt.Errorf("generate span ID: %w", err)
		}
		sc = trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID})
		extracted = trace.ContextWithSpanContext(ctx, sc)
		delete(carrier, "tracestate")
		propagator.Inject(extracted, carrier)
	} else {
		// Keep the valid parent byte-for-byte; normalize/drop invalid tracestate.
		delete(carrier, "tracestate")
		if state := sc.TraceState().String(); state != "" {
			carrier["tracestate"] = state
		}
	}
	return slimrpc.WithMetadata(extracted, carrier), sc.TraceID().String(), nil
}
