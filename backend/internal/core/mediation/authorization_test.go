package mediation

import (
	"context"
	"errors"
	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func TestAuthorizeDoesNotAssertApplication(t *testing.T) {
	for _, tc := range []struct {
		action req.Action
		err    error
	}{{req.ActionAllow, nil}, {req.ActionBlock, nil}, {req.ActionModify, nil}, {req.ActionUnspecified, errors.New("CF unavailable")}} {
		service := Service{CF: &fakeCF{action: tc.action, err: tc.err}, Store: &memoryStore{}}
		d, _ := service.Authorize(context.Background(), input())
		if d.Record.AppliedOutcome != req.OutcomeUnspecified || d.Record.UpstreamInvocation != req.UpstreamUnspecified {
			t.Fatalf("authorization fabricated application: %+v", d)
		}
		if d.Allow != (tc.action == req.ActionAllow && tc.err == nil) {
			t.Fatalf("incorrect decision: %+v", d)
		}
	}
}
