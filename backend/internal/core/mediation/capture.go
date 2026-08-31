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
		captured = captured[:p.MaxBytes]
	}
	return req.CapturedForm{ContentType: contentType, Body: captured, Truncated: truncated, Redacted: redacted, OriginalBodyBytes: int64(len(body))}
}
