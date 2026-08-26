package request

import (
	"bytes"
	"regexp"
)

type CapturePolicy struct {
	MaxBytes       int
	RedactPatterns []*regexp.Regexp
}

var defaultRedactPatterns = []struct {
	pattern     *regexp.Regexp
	replacement []byte
}{
	{regexp.MustCompile(`(?i)(["']?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|private[_-]?key|token|secret|password|authorization)["']?\s*[:=]\s*["'])[^"']*(["'])`), []byte("${1}[REDACTED]${2}")},
	{regexp.MustCompile(`(?i)(\b(?:api[_-]?key|access[_-]?token|refresh[_-]?token|private[_-]?key|token|secret|password|authorization)\b\s*=\s*)[^&\s,}]+`), []byte("${1}[REDACTED]")},
}

func (p CapturePolicy) Capture(contentType string, body []byte) CapturedForm {
	original := int64(len(body))
	redacted := false
	captured := append([]byte(nil), body...)
	for _, rule := range defaultRedactPatterns {
		if rule.pattern.Match(captured) {
			captured = rule.pattern.ReplaceAll(captured, rule.replacement)
			redacted = true
		}
	}
	for _, re := range p.RedactPatterns {
		if re.Match(captured) {
			captured = re.ReplaceAll(captured, []byte("[REDACTED]"))
			redacted = true
		}
	}
	truncated := false
	if p.MaxBytes >= 0 && len(captured) > p.MaxBytes {
		captured = append([]byte(nil), captured[:p.MaxBytes]...)
		truncated = true
	}
	return CapturedForm{ContentType: contentType, Body: bytes.Clone(captured), Truncated: truncated, Redacted: redacted, OriginalBodyBytes: original}
}
