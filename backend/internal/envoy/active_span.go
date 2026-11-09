// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import "go.opentelemetry.io/otel/trace"

// These headers are overwritten by the operator-owned native header mutation
// filter. They are trusted only with ActiveSpanBridge enabled and are removed
// before any request is forwarded, including requests outside mediation routes.
const ActiveTraceIDHeader = "x-ioc-active-trace-id"
const ActiveSpanIDHeader = "x-ioc-active-span-id"

func activeSpanReference(headers HeaderMap) (string, string, bool) {
	traceID, spanID := headers.Get(ActiveTraceIDHeader), headers.Get(ActiveSpanIDHeader)
	headers.Del(ActiveTraceIDHeader)
	headers.Del(ActiveSpanIDHeader)
	tid, te := trace.TraceIDFromHex(traceID)
	sid, se := trace.SpanIDFromHex(spanID)
	return traceID, spanID, te == nil && se == nil && tid.IsValid() && sid.IsValid() && tid.String() == traceID && sid.String() == spanID
}
