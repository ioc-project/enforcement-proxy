// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activitycontext

import (
	"crypto/rand"
	"encoding/hex"

	"go.opentelemetry.io/otel/trace"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
)

func EnsureTraceparent(headers HeaderMap) string {
	if traceID, ok := ValidTraceparent(headers.Get("traceparent")); ok {
		return traceID
	}
	traceID := RandomHex(16)
	headers.Set("traceparent", "00-"+traceID+"-"+RandomHex(8)+"-01")
	return traceID
}

func ValidTraceparent(value string) (string, bool) {
	return protocolcontext.ValidTraceparent(value)
}

func RandomHex(size int) string {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic("filter: random trace generation failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

type HeaderMap interface {
	Get(string) string
	Set(string, string)
	Del(string)
}

// These headers are overwritten by the operator-owned native header mutation
// filter. They are trusted only with ActiveSpanBridge enabled and are removed
// before any request is forwarded, including requests outside mediation routes.
const ActiveTraceIDHeader = "x-ioc-active-trace-id"

const ActiveSpanIDHeader = "x-ioc-active-span-id"

func ActiveSpanReference(headers HeaderMap) (string, string, bool) {
	traceID, spanID := headers.Get(ActiveTraceIDHeader), headers.Get(ActiveSpanIDHeader)
	headers.Del(ActiveTraceIDHeader)
	headers.Del(ActiveSpanIDHeader)
	tid, te := trace.TraceIDFromHex(traceID)
	sid, se := trace.SpanIDFromHex(spanID)
	return traceID, spanID, te == nil && se == nil && tid.IsValid() && sid.IsValid() && tid.String() == traceID && sid.String() == spanID
}
