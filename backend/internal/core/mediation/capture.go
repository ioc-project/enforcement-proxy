// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package mediation

import (
	"regexp"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

type CapturePolicy struct {
	MaxBytes  int
	Redactors []*regexp.Regexp
}

func (p CapturePolicy) Capture(contentType string, body []byte) req.CapturedForm {
	return p.CaptureObserved(contentType, body, int64(len(body)), false)
}

// CaptureObserved records a bounded in-memory prefix while retaining the total
// observed byte count.
func (p CapturePolicy) CaptureObserved(contentType string, body []byte, originalBodyBytes int64, forceTruncated bool) req.CapturedForm {
	if forceTruncated {
		// Generic redactors cannot safely match a value cut at an arbitrary byte.
		// Keep metadata only rather than risking persistence of a partial secret.
		return req.CapturedForm{ContentType: contentType, Truncated: true, OriginalBodyBytes: originalBodyBytes}
	}
	captured := append([]byte(nil), body...)
	redacted := false
	for _, pattern := range p.Redactors {
		if pattern == nil || !pattern.Match(captured) {
			continue
		}
		captured = pattern.ReplaceAll(captured, []byte("[REDACTED]"))
		redacted = true
	}
	truncated := len(captured) > p.MaxBytes
	if truncated {
		if len(captured) > p.MaxBytes {
			captured = captured[:p.MaxBytes]
		}
	}
	return req.CapturedForm{ContentType: contentType, Body: captured, Truncated: truncated, Redacted: redacted, OriginalBodyBytes: originalBodyBytes}
}
