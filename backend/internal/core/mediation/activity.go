// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package mediation

import (
	"context"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// ActivityReference prefers an explicitly supplied protocol activity carrier.
// Otherwise the transport must provide a valid OTel context. It creates no span.
func ActivityReference(ctx context.Context, metadata map[string]any) (string, string, error) {
	if value, present := metadata["traceparent"]; present {
		parent, ok := value.(string)
		if !ok || parent == "" {
			return "", "", fmt.Errorf("invalid activity traceparent")
		}
		ctx = propagation.TraceContext{}.Extract(trace.ContextWithSpanContext(ctx, trace.SpanContext{}), propagation.MapCarrier{"traceparent": parent})
	}
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return "", "", fmt.Errorf("activity trace/span context required")
	}
	return sc.TraceID().String(), sc.SpanID().String(), nil
}

func validateActivity(in Input) error {
	if strings.TrimSpace(in.Metadata.MASID) == "" || strings.TrimSpace(in.Metadata.SourceAgentID) == "" || strings.TrimSpace(in.Metadata.DestinationAgentID) == "" {
		return fmt.Errorf("MAS, source and destination identities required")
	}
	tid, err := trace.TraceIDFromHex(in.TraceID)
	if err != nil || !tid.IsValid() || tid.String() != in.TraceID {
		return fmt.Errorf("nonzero lowercase OTel trace ID required")
	}
	sid, err := trace.SpanIDFromHex(in.SpanID)
	if err != nil || !sid.IsValid() || sid.String() != in.SpanID {
		return fmt.Errorf("nonzero lowercase OTel span ID required")
	}
	return nil
}
