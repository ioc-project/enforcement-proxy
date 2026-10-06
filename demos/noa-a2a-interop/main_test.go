package main

import (
	"encoding/base64"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

const (
	topLevelTraceparent = "00-0123456789abcdef0123456789abcdef-1111111111111111-01"
	activityTraceparent = "00-0123456789abcdef0123456789abcdef-2222222222222222-01"
	expectedMessageJSON = `{"messageId":"message-1","metadata":{"observe":{"traceparent":"00-0123456789abcdef0123456789abcdef-2222222222222222-01"},"traceparent":"00-0123456789abcdef0123456789abcdef-1111111111111111-01"},"parts":[{"text":"Find Celestia schedule"}],"role":"ROLE_USER"}`
)

func TestCapturePreservesCarrierAndCanonicalHeldMessage(t *testing.T) {
	message := &a2a.Message{
		ID:    "message-1",
		Role:  a2a.MessageRoleUser,
		Parts: a2a.ContentParts{a2a.NewTextPart("Find Celestia schedule")},
		Metadata: map[string]any{
			"traceparent": topLevelTraceparent,
			"observe":     map[string]any{"traceparent": activityTraceparent},
		},
	}

	captured, err := captureMessage(message)
	if err != nil {
		t.Fatalf("capture message: %v", err)
	}
	if captured.Traceparent != topLevelTraceparent {
		t.Fatalf("top-level traceparent = %q, want %q", captured.Traceparent, topLevelTraceparent)
	}
	if captured.ObserveTraceparent != activityTraceparent {
		t.Fatalf("observe traceparent = %q, want %q", captured.ObserveTraceparent, activityTraceparent)
	}
	if got := captured.MessageJSON; got != base64.StdEncoding.EncodeToString([]byte(expectedMessageJSON)) {
		t.Fatalf("held message = %s, want %s", got, base64.StdEncoding.EncodeToString([]byte(expectedMessageJSON)))
	}
}
