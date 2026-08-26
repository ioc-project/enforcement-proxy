package request

import (
	"regexp"
	"strings"
	"testing"
)

func TestCaptureRedactsAndTruncates(t *testing.T) {
	p := CapturePolicy{MaxBytes: 12, RedactPatterns: []*regexp.Regexp{regexp.MustCompile(`secret=[^&]+`)}}
	got := p.Capture("text/plain", []byte("secret=token&abcdefghijklmnopqrstuvwxyz"))
	if !got.Redacted || !got.Truncated || got.OriginalBodyBytes == 0 {
		t.Fatalf("unexpected capture %#v", got)
	}
}

func TestCaptureRedactsCredentialFieldsByDefault(t *testing.T) {
	got := (CapturePolicy{MaxBytes: 1024}).Capture("application/json", []byte(`{"api_key":"top-secret","message":"safe"}`))
	if !got.Redacted || strings.Contains(string(got.Body), "top-secret") {
		t.Fatalf("default capture leaked credential: %#v", got)
	}
}

func TestCaptureRedactsPrivateKeyByDefault(t *testing.T) {
	got := (CapturePolicy{MaxBytes: 1024}).Capture("application/json", []byte(`{"private_key":"top-secret","message":"safe"}`))
	if !got.Redacted || strings.Contains(string(got.Body), "top-secret") {
		t.Fatalf("default capture leaked private key: %#v", got)
	}
}

func TestCapturePolicyWithoutExplicitLimitStoresNoBody(t *testing.T) {
	got := (CapturePolicy{}).Capture("text/plain", []byte("unbounded"))
	if !got.Truncated || len(got.Body) != 0 || got.OriginalBodyBytes != int64(len("unbounded")) {
		t.Fatalf("default capture must be bounded: %#v", got)
	}
}
