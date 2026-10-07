package a2a

import (
	"context"
	"errors"
	"go.opentelemetry.io/otel/propagation"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/testutil/auditpipeline"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type cfFunc func(context.Context, cf.Request) (req.Action, error)

func (f cfFunc) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }
func (cfFunc) Close() error                                                         { return nil }

type senderFunc func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error)

func (f senderFunc) SendMessage(c context.Context, r *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	return f(c, r)
}

type memoryStore struct {
	records  []req.Record
	err      error
	canceled bool
}

func (s *memoryStore) Create(c context.Context, r req.Record) error {
	s.canceled = c.Err() != nil
	s.records = append(s.records, r)
	return s.err
}
func validRoute() agentbridge.Route {
	return agentbridge.Route{MASID: "mas", Source: "org/ns/source", Bridge: "org/ns/bridge", Destination: "org/ns/destination"}
}
func execution() *a2asrv.ExecutorContext {
	return &a2asrv.ExecutorContext{TaskID: "local-task", ContextID: "local-context", Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("hello"))}
}
func executor(s *memoryStore) *Executor {
	return &Executor{Route: validRoute(), Mediation: mediation.Service{CF: cfFunc(func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil }), Store: s}, Sender: senderFunc(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		return a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("one"), a2a.NewTextPart("two")), nil
	}), Correlate: func(ctx context.Context) (context.Context, string, error) {
		ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"})
		return ctx, "0123456789abcdef0123456789abcdef", nil
	}, SessionID: func(context.Context) (string, bool) { return "session-1", true }, Timeout: time.Second, MaxBodyBytes: 4096}
}
func drain(t *testing.T, e *Executor, c context.Context, x *a2asrv.ExecutorContext) (a2a.TaskState, int, error) {
	t.Helper()
	var state a2a.TaskState
	parts := 0
	for ev, err := range e.Execute(c, x) {
		if err != nil {
			return state, parts, err
		}
		switch v := ev.(type) {
		case *a2a.TaskStatusUpdateEvent:
			state = v.Status.State
		case *a2a.TaskArtifactUpdateEvent:
			parts += len(v.Artifact.Parts)
		}
	}
	return state, parts, nil
}
func TestDispositionAndFinalAudit(t *testing.T) {
	for _, tt := range []struct {
		name               string
		action             req.Action
		cfErr, upstreamErr error
		state              a2a.TaskState
		calls              int
		outcome            req.Outcome
		upstream           req.UpstreamState
	}{
		{"allow", req.ActionAllow, nil, nil, a2a.TaskStateCompleted, 1, req.OutcomeAllowed, req.UpstreamCompleted},
		{"block", req.ActionBlock, nil, nil, a2a.TaskStateFailed, 0, req.OutcomeBlocked, req.UpstreamNotCalled},
		{"cf outage", "", errors.New("offline"), nil, a2a.TaskStateFailed, 0, req.OutcomeDegraded, req.UpstreamNotCalled},
		{"modify", req.ActionModify, nil, nil, a2a.TaskStateFailed, 0, req.OutcomeUnsupported, req.UpstreamNotCalled},
		{"inject", req.ActionInject, nil, nil, a2a.TaskStateFailed, 0, req.OutcomeUnsupported, req.UpstreamNotCalled},
		{"upstream error", req.ActionAllow, nil, errors.New("offline"), a2a.TaskStateFailed, 1, req.OutcomeAllowed, req.UpstreamAttempted},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &memoryStore{}
			e := executor(s)
			calls := 0
			e.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) { return tt.action, tt.cfErr })
			e.Sender = senderFunc(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
				calls++
				return a2a.NewMessage(a2a.MessageRoleAgent), tt.upstreamErr
			})
			state, _, err := drain(t, e, context.Background(), execution())
			if err != nil || state != tt.state || calls != tt.calls {
				t.Fatalf("state=%s calls=%d err=%v", state, calls, err)
			}
			if len(s.records) != 1 || s.records[0].AppliedOutcome != tt.outcome || s.records[0].UpstreamInvocation != tt.upstream {
				t.Fatalf("audit=%+v", s.records)
			}
		})
	}
}
func TestOperatorRouteAndMessageFidelity(t *testing.T) {
	s := &memoryStore{err: errors.New("journal unavailable")}
	e := executor(s)
	x := execution()
	x.Message.Metadata = map[string]any{"untrusted.policy_target": "attacker"}
	e.Mediation.CF = cfFunc(func(_ context.Context, r cf.Request) (req.Action, error) {
		if r.SourceAgentID != e.Route.Source || r.DestinationAgentID != e.Route.Destination || r.Extra[cf.KeySLIMSessionID] != "session-1" || r.Extra[cf.KeyItemKind] != cf.ItemKindL9Message {
			t.Fatalf("CF request=%+v", r)
		}
		return req.ActionAllow, nil
	})
	original := e.Sender
	e.Sender = senderFunc(func(c context.Context, r *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		if r.Message != x.Message || r.Config == nil || r.Config.ReturnImmediately {
			t.Fatal("request altered or not blocking")
		}
		return original.SendMessage(c, r)
	})
	state, parts, err := drain(t, e, context.Background(), x)
	if err != nil || state != a2a.TaskStateCompleted || parts != 2 {
		t.Fatalf("state=%s parts=%d err=%v", state, parts, err)
	}
}
func TestDeadlineAndAuditAfterCancellation(t *testing.T) {
	s := &memoryStore{}
	e := executor(s)
	e.Timeout = time.Millisecond
	e.Sender = senderFunc(func(c context.Context, _ *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		<-c.Done()
		return nil, c.Err()
	})
	state, _, err := drain(t, e, context.Background(), execution())
	if err != nil || state != a2a.TaskStateFailed || len(s.records) != 1 || s.canceled {
		t.Fatalf("state=%s canceled=%v err=%v audit=%+v", state, s.canceled, err, s.records)
	}
}
func TestRejectBeforeMediation(t *testing.T) {
	for _, name := range []string{"missing session", "oversize", "missing message", "canceled"} {
		t.Run(name, func(t *testing.T) {
			s := &memoryStore{}
			e := executor(s)
			x := execution()
			c := context.Background()
			switch name {
			case "missing session":
				e.SessionID = func(context.Context) (string, bool) { return "", false }
			case "oversize":
				e.MaxBodyBytes = 1
			case "missing message":
				x.Message = nil
			case "canceled":
				var cancel context.CancelFunc
				c, cancel = context.WithCancel(c)
				cancel()
			}
			e.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) {
				t.Fatal("CF must not be called")
				return "", nil
			})
			_, _, err := drain(t, e, c, x)
			if err == nil || len(s.records) != 0 {
				t.Fatalf("err=%v records=%v", err, s.records)
			}
		})
	}
}

func TestUpstreamTaskArtifactsArePreserved(t *testing.T) {
	s := &memoryStore{}
	e := executor(s)
	artifact := &a2a.Artifact{ID: "upstream-artifact", Name: "report", Metadata: map[string]any{"format": "json"}, Parts: a2a.ContentParts{a2a.NewTextPart("report")}}
	e.Sender = senderFunc(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		return &a2a.Task{ID: "upstream-task", Status: a2a.TaskStatus{State: a2a.TaskStateCompleted}, Artifacts: []*a2a.Artifact{artifact}}, nil
	})
	seen := false
	for event, err := range e.Execute(context.Background(), execution()) {
		if err != nil {
			t.Fatal(err)
		}
		if ev, ok := event.(*a2a.TaskArtifactUpdateEvent); ok {
			seen = true
			if ev.TaskID != "local-task" || ev.Artifact.ID != artifact.ID || ev.Artifact.Name != artifact.Name || ev.Artifact.Metadata["format"] != "json" {
				t.Fatalf("artifact event=%+v artifact=%+v", ev, ev.Artifact)
			}
		}
	}
	if !seen {
		t.Fatal("missing artifact")
	}
}
func TestIncompleteOrInvalidUpstreamNeverReportsCompletion(t *testing.T) {
	for _, result := range []a2a.SendMessageResult{nil, (*a2a.Message)(nil), (*a2a.Task)(nil), &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, &a2a.Task{Status: a2a.TaskStatus{State: a2a.TaskStateFailed}}} {
		s := &memoryStore{}
		e := executor(s)
		e.Sender = senderFunc(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) { return result, nil })
		state, _, err := drain(t, e, context.Background(), execution())
		if err != nil || state != a2a.TaskStateFailed || len(s.records) != 1 {
			t.Fatalf("state=%s err=%v records=%v", state, err, s.records)
		}
	}
}
func TestExplicitFailOpenUsesCorePosture(t *testing.T) {
	s := &memoryStore{}
	e := executor(s)
	e.Mediation.FailurePosture = mediation.FailOpen
	e.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) {
		return "", status.Error(codes.Unavailable, "offline")
	})
	state, _, err := drain(t, e, context.Background(), execution())
	if err != nil || state != a2a.TaskStateCompleted || s.records[0].AppliedOutcome != req.OutcomeDegraded {
		t.Fatalf("state=%s err=%v records=%v", state, err, s.records)
	}
}

func TestA2AObserveActivityReferenceOverridesTransportSpan(t *testing.T) {
	for _, carrier := range []any{map[string]any{"traceparent": "00-0123456789abcdef0123456789abcdef-2222222222222222-01"}, map[string]any{"traceparent": "bad"}, "bad"} {
		e := executor(&memoryStore{})
		calls := 0
		e.Mediation.CF = cfFunc(func(_ context.Context, r cf.Request) (req.Action, error) {
			calls++
			if r.TraceID != "0123456789abcdef0123456789abcdef" || r.SpanID != "2222222222222222" || r.SourceAgentID != e.Route.Source || r.DestinationAgentID != e.Route.Destination {
				t.Fatalf("wrong activity reference: %+v", r)
			}
			return req.ActionBlock, nil
		})
		x := execution()
		x.Message.Metadata = map[string]any{"observe": carrier}
		_, _, err := drain(t, e, context.Background(), x)
		if (err == nil && calls != 1) || (err != nil && calls != 0) {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	}
}

func TestLocalMetadataErrorsNeverInvokeA2AUpstream(t *testing.T) {
	for _, cause := range []error{cf.ErrInvalidExtra, cf.ErrUnregisteredExtraKey} {
		s := &memoryStore{}
		e := executor(s)
		e.Mediation.FailurePosture = mediation.FailOpen
		e.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) { return "", cause })
		e.Sender = senderFunc(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
			t.Fatal("local error reached upstream")
			return nil, nil
		})
		state, _, err := drain(t, e, context.Background(), execution())
		if err != nil || state != a2a.TaskStateFailed || len(s.records) != 1 || s.records[0].DegradationReason != "local_validation" || s.records[0].UpstreamInvocation != req.UpstreamNotCalled {
			t.Fatalf("state=%s err=%v records=%+v", state, err, s.records)
		}
	}
}
func TestCancelDoesNotClaimRemoteCancellation(t *testing.T) {
	e := executor(&memoryStore{})
	for _, err := range e.Cancel(context.Background(), nil) {
		if !errors.Is(err, a2a.ErrTaskNotCancelable) {
			t.Fatalf("err=%v", err)
		}
	}
}

func TestCompletedTaskStatusMessagePreserved(t *testing.T) {
	s := &memoryStore{}
	e := executor(s)
	message := a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("answer in status"))
	message.TaskID = "upstream-task"
	e.Sender = senderFunc(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		return &a2a.Task{ID: "upstream-task", Status: a2a.TaskStatus{State: a2a.TaskStateCompleted, Message: message}}, nil
	})
	seen := false
	for event, err := range e.Execute(context.Background(), execution()) {
		if err != nil {
			t.Fatal(err)
		}
		if ev, ok := event.(*a2a.TaskStatusUpdateEvent); ok && ev.Status.State == a2a.TaskStateCompleted {
			seen = true
			if ev.Status.Message == nil || len(ev.Status.Message.Parts) != 1 || ev.Status.Message.TaskID != "local-task" {
				t.Fatalf("status=%+v", ev.Status)
			}
		}
	}
	if !seen {
		t.Fatal("missing completion")
	}
	if message.TaskID != "upstream-task" {
		t.Fatal("mutated upstream message")
	}
}

func TestTraceResolutionFailurePreventsMediation(t *testing.T) {
	s := &memoryStore{}
	e := executor(s)
	e.Correlate = func(context.Context) (context.Context, string, error) {
		return nil, "", errors.New("correlation failed")
	}
	e.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) {
		t.Fatal("CF invoked without correlation")
		return "", nil
	})
	e.Sender = senderFunc(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
		t.Fatal("upstream invoked without correlation")
		return nil, nil
	})
	_, _, err := drain(t, e, context.Background(), execution())
	if err == nil || len(s.records) != 0 {
		t.Fatalf("err=%v records=%v", err, s.records)
	}
}

func TestA2AFinalEvidenceThroughController(t *testing.T) {
	for _, mode := range []string{"allow", "block", "fail_open", "fail_closed", "cancel_allow", "cancel_fail_open"} {
		t.Run(mode, func(t *testing.T) {
			pipeline := auditpipeline.New(t)
			e := executor(&memoryStore{})
			e.Mediation.Store = pipeline.Journal
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			action := req.ActionAllow
			outcome := req.OutcomeAllowed
			upstream := req.UpstreamCompleted
			calls := 0
			wantCalls := 1
			if mode == "block" {
				action = req.ActionBlock
				outcome = req.OutcomeBlocked
				upstream = req.UpstreamNotCalled
				wantCalls = 0
			}
			if mode == "fail_open" || mode == "fail_closed" || mode == "cancel_fail_open" {
				action = req.ActionUnspecified
				outcome = req.OutcomeDegraded
				e.Mediation.FailurePosture = mediation.FailOpen
			}
			if mode == "fail_closed" {
				e.Mediation.FailurePosture = mediation.FailClosed
				upstream = req.UpstreamNotCalled
				wantCalls = 0
			}
			if mode == "cancel_allow" || mode == "cancel_fail_open" {
				outcome = req.OutcomeDegraded
				upstream = req.UpstreamNotCalled
				wantCalls = 0
			}
			e.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) {
				if mode == "cancel_allow" || mode == "cancel_fail_open" {
					cancel()
				}
				if action == req.ActionUnspecified {
					return action, status.Error(codes.Unavailable, "CF offline")
				}
				return action, nil
			})
			e.Sender = senderFunc(func(context.Context, *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
				calls++
				return a2a.NewMessage(a2a.MessageRoleAgent), nil
			})
			_, _, err := drain(t, e, ctx, execution())
			if err != nil || calls != wantCalls {
				t.Fatalf("calls=%d want=%d err=%v", calls, wantCalls, err)
			}
			r := pipeline.Record(t)
			if r.ReturnedDisposition != action || r.AppliedOutcome != outcome || r.UpstreamInvocation != upstream {
				t.Fatalf("record=%+v", r)
			}
			if (mode == "cancel_allow" || mode == "cancel_fail_open") && r.DegradationReason != "canceled_before_upstream" {
				t.Fatalf("reason=%s", r.DegradationReason)
			}
		})
	}
}
