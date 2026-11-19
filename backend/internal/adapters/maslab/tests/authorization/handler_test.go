// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package authorization_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/enforcement/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/admission"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab"
	support "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/maslab/tests/internal/testsupport"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/auditpipeline"
)

func TestReferenceOnlyDecisionAndCFNAudit(t *testing.T) {
	for _, kind := range []string{"delegation", "tool", "release"} {
		for _, allow := range []bool{true, false} {
			t.Run(kind+"/"+map[bool]string{true: "allow", false: "block"}[allow], func(t *testing.T) {
				var cfCalls, effects atomic.Int64
				pipeline := auditpipeline.New(t)
				in := support.Request()
				in.Kind = kind
				if kind == "tool" {
					in.Tool = "write"
				}
				client := support.Client(func(_ context.Context, r *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
					cfCalls.Add(1)
					if r.Payload.SourceAgentId != "agent-1" || r.Payload.DestinationAgentId != "agent-2" || r.Payload.MasId != "mas" || r.Payload.TraceId != in.TraceID || r.Payload.SpanId != in.SpanID {
						t.Errorf("incorrect identity/activity: %v", r)
					}
					item := cf.ItemKindL9Message
					if kind == "tool" {
						item = cf.ItemKindToolCall
					}
					if r.Extra[cf.KeyAdapter] != cf.AdapterMasLab || r.Extra[cf.KeyTransport] != cf.TransportHTTP || r.Extra[cf.KeyItemKind] != item || r.Extra[cf.KeyObserveSessionID] != in.SessionID {
						t.Errorf("incorrect registered metadata: %v", r.Extra)
					}
					action := api.GetDispositionResponse_ACTION_BLOCK
					if allow {
						action = api.GetDispositionResponse_ACTION_ALLOW
					}
					return &api.GetDispositionResponse{Action: action}, nil
				})
				h, err := maslab.NewHandler(support.Config(), mediation.Service{CF: client, Store: pipeline.Delivery}, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				w := support.Serve(h, in, "spiffe://test/sender")
				var out maslab.Response
				if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				if w.Code != http.StatusOK || out.EvaluationID != in.EvaluationID || (out.Decision == "allow") != allow || cfCalls.Load() != 1 {
					t.Fatalf("response=%d %s calls=%d", w.Code, w.Body, cfCalls.Load())
				}
				// Model the cooperative caller with an independent destination.
				destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					effects.Add(1)
					w.WriteHeader(http.StatusNoContent)
				}))
				defer destination.Close()
				if out.Decision == "allow" {
					r, err := http.Post(destination.URL, "application/json", strings.NewReader(`{}`))
					if err != nil {
						t.Fatal(err)
					}
					r.Body.Close()
				}
				if effects.Load() != map[bool]int64{true: 1, false: 0}[allow] {
					t.Fatal("denied operation reached the independent destination")
				}
				record := pipeline.Record(t)
				if record.ID != out.AuthorizationRecordID || record.Authorization == nil || record.Authorization.EvaluationID != in.EvaluationID || record.Authorization.SendTraceID != in.SendTraceID || record.Authorization.SendSpanID != in.SendSpanID {
					t.Fatalf("incorrect authorization correlation: %+v", record)
				}
				if record.AppliedOutcome != req.OutcomeUnspecified || record.UpstreamInvocation != req.UpstreamUnspecified || len(record.SubmittedForm.Body) != 0 {
					t.Fatalf("authorization claimed application execution or content: %+v", record)
				}
			})
		}
	}
}

func TestInvalidRequestsDoNotReachCF(t *testing.T) {
	var calls atomic.Int64
	h, _ := support.Handler(t, func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
		calls.Add(1)
		return nil, errors.New("must not run")
	}, time.Second)
	for _, identity := range []string{"", "spiffe://test/outsider"} {
		if support.Serve(h, support.Request(), identity).Code != http.StatusForbidden {
			t.Fatal("untrusted identity accepted")
		}
	}
	for _, change := range []func(*maslab.Request){
		func(r *maslab.Request) { r.EvaluationID = "bad id" },
		func(r *maslab.Request) { r.TraceID = "wrong" },
		func(r *maslab.Request) { r.SpanID = strings.Repeat("0", 16) },
		func(r *maslab.Request) { r.SendSpanID = "ABCDEF0123456789" },
		func(r *maslab.Request) { r.SessionID = "bad\nvalue" },
		func(r *maslab.Request) { r.DeadlineMS = 1 },
		func(r *maslab.Request) { r.Destination = "unknown" },
		func(r *maslab.Request) { r.Kind = "tool"; r.Tool = "delete" },
		func(r *maslab.Request) { r.Tool = "write" },
	} {
		in := support.Request()
		change(&in)
		if support.Serve(h, in, "spiffe://test/sender").Code < 400 {
			t.Fatalf("invalid request accepted: %+v", in)
		}
	}
	valid, _ := json.Marshal(support.Request())
	for _, raw := range [][]byte{[]byte(`{"content":"not a reference"}`), append(append([]byte{}, valid...), []byte(`{}`)...), []byte(`{`), []byte(strings.Repeat(" ", 16<<10) + string(valid))} {
		if support.ServeRaw(context.Background(), h, http.MethodPost, "/evaluate", raw, "spiffe://test/sender").Code != http.StatusBadRequest {
			t.Fatal("invalid or oversized body accepted")
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid requests reached CF %d times", calls.Load())
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/evaluate", http.StatusMethodNotAllowed},
		{http.MethodPost, "/unknown", http.StatusNotFound},
		{http.MethodGet, "/healthz", http.StatusOK},
	} {
		if w := support.ServeRaw(context.Background(), h, tc.method, tc.path, nil, "spiffe://test/sender"); w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected route result: %d %s", w.Code, w.Body)
		}
	}
}

func TestUnsupportedActionsRetainAuditClassification(t *testing.T) {
	for action, response := range map[req.Action]*api.GetDispositionResponse{
		req.ActionModify: {Action: api.GetDispositionResponse_ACTION_MODIFY},
		req.ActionInject: {Action: api.GetDispositionResponse_ACTION_INJECT},
	} {
		for _, kind := range []string{"delegation", "tool", "release"} {
			t.Run(string(action)+"/"+kind, func(t *testing.T) {
				var calls atomic.Int64
				h, store := support.Handler(t, func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
					calls.Add(1)
					return response, nil
				}, time.Second)
				in := support.Request()
				in.Kind = kind
				if kind == "tool" {
					in.Tool = "write"
				}
				w := support.Serve(h, in, "spiffe://test/sender")
				var out maslab.Response
				if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				if w.Code != http.StatusServiceUnavailable || out.Decision != "deny" || out.EvaluationID != in.EvaluationID || calls.Load() != 1 {
					t.Fatalf("response=%d %s calls=%d", w.Code, w.Body, calls.Load())
				}
				if len(store.Values) != 1 {
					t.Fatalf("got %d audit records, want one", len(store.Values))
				}
				record := store.Values[0]
				if record.ReturnedDisposition != action || record.DegradationReason != "unsupported_disposition" {
					t.Fatalf("unsupported CF action lost its audit classification: %+v", record)
				}
				if record.ID != out.AuthorizationRecordID || record.Authorization == nil || record.Authorization.EvaluationID != in.EvaluationID || record.Authorization.MessageID != in.EvaluationID || record.Authorization.SendTraceID != in.SendTraceID || record.Authorization.SendSpanID != in.SendSpanID {
					t.Fatalf("incorrect authorization correlation: %+v", record)
				}
				if record.AppliedOutcome != req.OutcomeUnspecified || record.UpstreamInvocation != req.UpstreamUnspecified {
					t.Fatalf("authorization claimed application execution: %+v", record)
				}
			})
		}
	}
}

func TestDeadlineCancellationAndUnsupportedActionNeverAllow(t *testing.T) {
	for _, mode := range []string{"deadline", "cancel", "error", "unsupported", "unrecognized"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h, store := support.Handler(t, func(c context.Context, _ *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
				switch mode {
				case "cancel":
					cancel()
					fallthrough
				case "deadline":
					<-c.Done()
					// A late policy result cannot undo cancellation or expiry.
					return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
				case "error":
					return nil, errors.New("private service detail")
				case "unrecognized":
					return &api.GetDispositionResponse{}, nil
				default:
					return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_MODIFY}, nil
				}
			}, 40*time.Millisecond)
			raw, _ := json.Marshal(support.Request())
			w := support.ServeRaw(ctx, h, http.MethodPost, "/evaluate", raw, "spiffe://test/sender")
			if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "allow") || strings.Contains(w.Body.String(), "private") {
				t.Fatalf("failure allowed or leaked details: %d %s", w.Code, w.Body)
			}
			if len(store.Values) != 1 {
				t.Fatalf("got %d audit records, want one", len(store.Values))
			}
			switch mode {
			case "deadline", "cancel":
				if store.Values[0].DegradationReason != "authorization_deadline_or_cancellation" {
					t.Fatalf("lost deadline/cancellation classification: %+v", store.Values[0])
				}
			case "error":
				if store.Values[0].DegradationReason != "posture=fail_closed trigger=cf_error" {
					t.Fatalf("lost CF error classification: %+v", store.Values[0])
				}
			case "unrecognized":
				if !strings.Contains(store.Values[0].DegradationReason, cf.ErrUnsupportedAction.Error()) {
					t.Fatalf("lost existing unsupported-action classification: %+v", store.Values[0])
				}
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h, _ := support.Handler(t, func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
		t.Error("pre-cancelled request dispatched")
		return nil, nil
	}, time.Second)
	raw, _ := json.Marshal(support.Request())
	if support.ServeRaw(ctx, h, http.MethodPost, "/evaluate", raw, "spiffe://test/sender").Code != http.StatusServiceUnavailable {
		t.Fatal("pre-cancelled request accepted")
	}
}

func TestAdmissionAndConcurrentCorrelation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	pool := admission.New(1)
	h, _ := support.Handler(t, func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
		close(entered)
		<-release
		return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
	}, time.Second, maslab.Dependencies{Requests: pool})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- support.Serve(h, support.Request(), "spiffe://test/sender") }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not enter CF")
	}
	w := support.Serve(h, support.Request(), "spiffe://test/sender")
	close(release)
	if w.Code != http.StatusServiceUnavailable || (<-done).Code != http.StatusOK || pool.InUse() != 0 {
		t.Fatal("admission did not bound and release requests")
	}
	var calls atomic.Int64
	h, store := support.Handler(t, func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
		calls.Add(1)
		return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
	}, time.Second)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			in := support.Request()
			w := support.Serve(h, in, "spiffe://test/sender")
			var out maslab.Response
			if json.Unmarshal(w.Body.Bytes(), &out) != nil || w.Code != 200 || out.EvaluationID != in.EvaluationID {
				t.Error("mixed concurrent responses")
			}
		})
	}
	wg.Wait()
	if calls.Load() != 12 || len(store.Values) != 12 {
		t.Fatal("lost concurrent decisions")
	}
}

type recordFunc func(context.Context, req.Record) error

func (f recordFunc) Create(ctx context.Context, r req.Record) error { return f(ctx, r) }

func TestAuditFailureDoesNotChangeDecisionButCallerCancellationPreventsReply(t *testing.T) {
	for _, cancelAtRecord := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		client := support.Client(func(context.Context, *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
			return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
		})
		store := recordFunc(func(context.Context, req.Record) error {
			if cancelAtRecord {
				cancel()
			}
			return errors.New("audit delivery unavailable")
		})
		h, err := maslab.NewHandler(support.Config(), mediation.Service{CF: client, Store: store}, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(support.Request())
		w := support.ServeRaw(ctx, h, http.MethodPost, "/evaluate", raw, "spiffe://test/sender")
		cancel()
		want := http.StatusOK
		if cancelAtRecord {
			want = http.StatusServiceUnavailable
		}
		if w.Code != want || strings.Contains(w.Body.String(), `"decision":"allow"`) == cancelAtRecord {
			t.Fatalf("invalid post-audit decision: %d %s", w.Code, w.Body)
		}
	}
}

func TestCallerDeadlineBoundsCF(t *testing.T) {
	in := support.Request()
	in.DeadlineMS = time.Now().Add(500 * time.Millisecond).UnixMilli()
	h, _ := support.Handler(t, func(ctx context.Context, _ *api.GetDispositionRequest) (*api.GetDispositionResponse, error) {
		deadline, ok := ctx.Deadline()
		if !ok || !deadline.Before(time.UnixMilli(in.DeadlineMS)) {
			t.Error("CF deadline did not retain the caller's budget and response reserve")
		}
		<-ctx.Done()
		return &api.GetDispositionResponse{Action: api.GetDispositionResponse_ACTION_ALLOW}, nil
	}, 5*time.Second)
	w := support.Serve(h, in, "spiffe://test/sender")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("late result allowed: %d %s", w.Code, w.Body)
	}
}
