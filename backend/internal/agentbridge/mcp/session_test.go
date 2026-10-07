package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go.opentelemetry.io/otel/propagation"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/agentbridge"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/testutil/auditpipeline"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mcpExchangeFunc func(context.Context, []byte, bool) ([]byte, error)

func (f mcpExchangeFunc) Exchange(c context.Context, b []byte, reply bool) ([]byte, error) {
	return f(c, b, reply)
}

func TestMCPNotificationFailuresNeverReply(t *testing.T) {
	for _, failure := range []string{"correlation", "publish", "deadline"} {
		t.Run(failure, func(t *testing.T) {
			s := mcpSession(t, &memoryStore{})
			s.phase = 1
			s.Peer = mcpExchangeFunc(func(context.Context, []byte, bool) ([]byte, error) { return nil, errors.New("publish failed") })
			if failure == "correlation" {
				s.Correlate = func(context.Context) (context.Context, string, error) { return nil, "", errors.New("failed") }
			}
			if failure == "deadline" {
				s.Correlate = func(c context.Context) (context.Context, string, error) {
					canceled, cancel := context.WithCancel(c)
					cancel()
					return canceled, "trace", nil
				}
			}
			response, err := s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
			if err == nil || len(response) != 0 {
				t.Fatalf("notification reply=%s err=%v", response, err)
			}
		})
	}
}

func TestMCPTimeoutFinalizesAudit(t *testing.T) {
	store := &memoryStore{err: errors.New("journal unavailable")}
	s := mcpSession(t, store)
	s.Timeout = time.Millisecond
	s.Peer = mcpExchangeFunc(func(c context.Context, _ []byte, _ bool) ([]byte, error) { <-c.Done(); return nil, c.Err() })
	response, err := s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo"}}`))
	if err == nil || !bytes.Contains(response, []byte("upstream request failed")) || len(store.records) != 1 || store.canceled || store.records[0].UpstreamInvocation != req.UpstreamAttempted {
		t.Fatalf("response=%s err=%v records=%+v", response, err, store.records)
	}
}

func TestMCPCancellationAfterCFDoesNotInvokeUpstream(t *testing.T) {
	for _, posture := range []mediation.FailurePosture{mediation.FailClosed, mediation.FailOpen} {
		store := &memoryStore{}
		s := mcpSession(t, store)
		ctx, cancel := context.WithCancel(context.Background())
		s.Mediation.FailurePosture = posture
		s.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) { cancel(); return "", context.Canceled })
		s.Peer = mcpExchangeFunc(func(context.Context, []byte, bool) ([]byte, error) {
			t.Fatal("canceled upstream invoked")
			return nil, nil
		})
		_, _ = s.Handle(ctx, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo"}}`))
		if len(store.records) != 1 || store.records[0].UpstreamInvocation != req.UpstreamNotCalled || store.canceled {
			t.Fatalf("audit=%+v", store.records)
		}
	}
}

func TestMCPInvalidUpstreamRequiresTeardown(t *testing.T) {
	for _, response := range []string{`{`, `{"jsonrpc":"2.0","id":4,"result":{}}`, `{"jsonrpc":"2.0","id":3,"result":{},"error":{}}`, `{"jsonrpc":"2.0","method":"sampling/createMessage","id":3}`, `{"jsonrpc":"2.0","id":3,"Result":{}}`, `{"jsonrpc":"2.0","id":3,"result":null}`, `{"jsonrpc":"2.0","id":3,"error":{}}`, `{"jsonrpc":"2.0","id":3,"result":{"task":{"taskId":"deferred"}}}`} {
		store := &memoryStore{}
		s := mcpSession(t, store)
		s.Peer = mcpExchangeFunc(func(context.Context, []byte, bool) ([]byte, error) { return []byte(response), nil })
		_, err := s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo"}}`))
		if err == nil || len(store.records) != 1 || store.records[0].UpstreamInvocation != req.UpstreamAttempted {
			t.Fatalf("response=%s err=%v audit=%+v", response, err, store.records)
		}
	}
}

func TestMCPBoundsAndAuditCapture(t *testing.T) {
	store := &memoryStore{}
	s := mcpSession(t, store)
	s.Mediation.Capture = mediation.CapturePolicy{MaxBytes: 16}
	request := []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo"}}`)
	_, err := s.Handle(context.Background(), request)
	if err != nil || len(store.records) != 1 || !store.records[0].SubmittedForm.Truncated || len(store.records[0].SubmittedForm.Body) != 16 {
		t.Fatalf("capture=%+v err=%v", store.records, err)
	}
	s.MaxBodyBytes = len(request) - 1
	s.Peer = mcpExchangeFunc(func(context.Context, []byte, bool) ([]byte, error) { t.Fatal("oversize forwarded"); return nil, nil })
	response, err := s.Handle(context.Background(), request)
	if err == nil || len(store.records) != 1 || !bytes.Contains(response, []byte("body limit")) {
		t.Fatalf("oversize response=%s err=%v", response, err)
	}
}

func TestMCPNumericNegativeZeroID(t *testing.T) {
	s := mcpSession(t, &memoryStore{})
	s.Peer = mcpExchangeFunc(func(_ context.Context, body []byte, _ bool) ([]byte, error) {
		if !bytes.Contains(body, []byte(`"id":-0`)) {
			t.Fatal("request ID rewritten")
		}
		return []byte(`{"jsonrpc":"2.0","id":0,"result":{"content":[]}}`), nil
	})
	response, err := s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":-0,"method":"tools/call","params":{"name":"echo"}}`))
	if err != nil || bytes.Contains(response, []byte(`"error"`)) {
		t.Fatalf("response=%s err=%v", response, err)
	}
}

func TestMCPRejectsIncompatibleNegotiation(t *testing.T) {
	for _, caps := range []string{`null`, `{"tools":{"listChanged":true}}`, `{"tools":{},"resources":{}}`, `{"tools":{},"experimental":{"extension":{}}}`, `{"tools":null}`} {
		s := mcpSession(t, &memoryStore{})
		s.phase = 0
		s.Peer = mcpExchangeFunc(func(context.Context, []byte, bool) ([]byte, error) {
			return []byte(`{"jsonrpc":"2.0","id":9,"result":{"protocolVersion":"2025-11-25","capabilities":` + caps + `,"serverInfo":{"name":"test","version":"1"}}}`), nil
		})
		response, err := s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":9,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
		if err == nil || !bytes.Contains(response, []byte(`"error"`)) {
			t.Fatalf("caps=%s response=%s err=%v", caps, response, err)
		}
	}
}

func mcpSession(t *testing.T, store *memoryStore) *Session {
	t.Helper()
	s := &Session{
		Mediation: mediation.Service{CF: cfFunc(func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil }), Store: store},
		Route:     agentbridge.Route{MASID: "mas", Source: "org/ns/source", Bridge: "org/ns/bridge", Destination: "org/ns/destination"},
		SessionID: "session-1", MaxBodyBytes: 4096, Timeout: time.Second,
		Correlate: func(ctx context.Context) (context.Context, string, error) {
			ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"})
			return ctx, "0123456789abcdef0123456789abcdef", nil
		},
	}
	s.Peer = mcpExchangeFunc(func(_ context.Context, b []byte, reply bool) ([]byte, error) {
		if !reply {
			return nil, nil
		}
		var r struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		result := `{"content":[{"type":"text","text":"ok"}]}`
		if r.Method == "initialize" {
			result = `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1"}}`
		}
		return []byte(`{"jsonrpc":"2.0","id":` + string(r.ID) + `,"result":` + result + `}`), nil
	})
	for _, body := range []string{`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`, `{"jsonrpc":"2.0","method":"notifications/initialized"}`} {
		response, err := s.Handle(context.Background(), []byte(body))
		if err != nil || bytes.Contains(response, []byte(`"error"`)) {
			t.Fatalf("initialize: %s %v", response, err)
		}
	}
	return s
}

func TestMCPToolDisposition(t *testing.T) {
	for _, tt := range []struct {
		name    string
		action  req.Action
		cfErr   error
		posture mediation.FailurePosture
		calls   int
		outcome req.Outcome
		message string
	}{
		{"allow", req.ActionAllow, nil, "", 1, req.OutcomeAllowed, "ok"},
		{"block", req.ActionBlock, nil, "", 0, req.OutcomeBlocked, "blocked by enforcement"},
		{"outage closed", "", errors.New("offline"), "", 0, req.OutcomeDegraded, "enforcement unavailable"},
		{"outage open", "", status.Error(codes.Unavailable, "offline"), mediation.FailOpen, 1, req.OutcomeDegraded, "ok"},
		{"invalid metadata open", "", cf.ErrInvalidExtra, mediation.FailOpen, 0, req.OutcomeDegraded, "invalid enforcement input"},
		{"unregistered metadata open", "", cf.ErrUnregisteredExtraKey, mediation.FailOpen, 0, req.OutcomeDegraded, "invalid enforcement input"},
		{"modify", req.ActionModify, nil, "", 0, req.OutcomeUnsupported, "unsupported enforcement disposition"},
		{"inject", req.ActionInject, nil, "", 0, req.OutcomeUnsupported, "unsupported enforcement disposition"},
		{"unknown", req.Action("future"), nil, "", 0, req.OutcomeUnsupported, "unsupported enforcement disposition"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &memoryStore{}
			s := mcpSession(t, store)
			s.Mediation.FailurePosture = tt.posture
			s.Mediation.CF = cfFunc(func(_ context.Context, r cf.Request) (req.Action, error) {
				if r.Extra[cf.KeyItemKind] != cf.ItemKindToolCall || r.Extra[cf.KeyTransport] != cf.TransportSLIM || r.Extra[cf.KeySLIMSessionID] != "session-1" || r.SourceAgentID != s.Route.Source || r.DestinationAgentID != s.Route.Destination || len(r.Extra) != 5 {
					t.Fatalf("CF metadata: %+v", r)
				}
				return tt.action, tt.cfErr
			})
			body := []byte("{\n \"jsonrpc\":\"2.0\",\"id\":9007199254740993,\"method\":\"tools/call\",\"params\":{\"name\":\"echo\",\"arguments\":{\"secret\":\"never in CF\"},\"_meta\":{\"source\":\"forged\"}}}")
			calls := 0
			peer := s.Peer
			s.Peer = mcpExchangeFunc(func(c context.Context, b []byte, reply bool) ([]byte, error) {
				calls++
				if !bytes.Equal(b, body) || !reply {
					t.Fatal("request altered")
				}
				return peer.Exchange(c, b, reply)
			})
			response, err := s.Handle(context.Background(), body)
			if err != nil || calls != tt.calls || !strings.Contains(string(response), tt.message) || !strings.Contains(string(response), "9007199254740993") {
				t.Fatalf("response=%s err=%v calls=%d", response, err, calls)
			}
			if tt.name == "block" && !bytes.Contains(response, []byte(`"isError":true`)) {
				t.Fatalf("not MCP tool error: %s", response)
			}
			if len(store.records) != 1 || store.records[0].AppliedOutcome != tt.outcome || store.records[0].Protocol != "mcp" || store.records[0].Route != "tools/call" {
				t.Fatalf("audit=%+v", store.records)
			}
			want := req.UpstreamNotCalled
			if tt.calls > 0 {
				want = req.UpstreamCompleted
			}
			if store.records[0].UpstreamInvocation != want {
				t.Fatalf("upstream=%s", store.records[0].UpstreamInvocation)
			}
		})
	}
}

func TestMCPActivityReferenceOverridesTransportSpan(t *testing.T) {
	for _, span := range []string{"2222222222222222", "3333333333333333", "invalid"} {
		s := mcpSession(t, &memoryStore{})
		calls := 0
		s.Mediation.CF = cfFunc(func(_ context.Context, r cf.Request) (req.Action, error) {
			calls++
			if r.TraceID != "0123456789abcdef0123456789abcdef" || r.SpanID != span || r.SourceAgentID != s.Route.Source || r.DestinationAgentID != s.Route.Destination {
				t.Fatalf("wrong activity reference: %+v", r)
			}
			return req.ActionBlock, nil
		})
		response, err := s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","_meta":{"traceparent":"00-0123456789abcdef0123456789abcdef-`+span+`-01"}}}`))
		if err != nil || (span == "invalid" && (calls != 0 || !bytes.Contains(response, []byte("activity trace/span reference required")))) || (span != "invalid" && calls != 1) {
			t.Fatalf("span=%s calls=%d response=%s err=%v", span, calls, response, err)
		}
	}
}

func TestMCPRejectsUnsupportedAndMalformedBeforeCF(t *testing.T) {
	for _, body := range []string{
		`[]`, `null`, `{`, `{"jsonrpc":"2.0","id":null,"method":"tools/call"}`,
		`{"jsonrpc":"2.0","id":true,"method":"tools/call"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","method":"ping"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","Method":"ping","params":{"name":"echo"}}`,
		`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"file:///x"}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x","arguments":[]}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x","task":{}}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x","_meta":{"progressToken":1}}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`,
	} {
		t.Run(body, func(t *testing.T) {
			store := &memoryStore{}
			s := mcpSession(t, store)
			s.Peer = mcpExchangeFunc(func(context.Context, []byte, bool) ([]byte, error) { t.Fatal("upstream called"); return nil, nil })
			s.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) { t.Fatal("CF called"); return "", nil })
			response, _ := s.Handle(context.Background(), []byte(body))
			if !bytes.Contains(response, []byte(`"error"`)) || len(store.records) != 0 {
				t.Fatalf("response=%s audit=%v", response, store.records)
			}
		})
	}
}

type cfFunc func(context.Context, cf.Request) (req.Action, error)

func (f cfFunc) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }
func (cfFunc) Close() error                                                         { return nil }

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

func TestMCPFinalEvidenceThroughController(t *testing.T) {
	for _, mode := range []string{"allow", "block", "fail_open", "fail_closed", "cancel_allow", "cancel_fail_open"} {
		t.Run(mode, func(t *testing.T) {
			pipeline := auditpipeline.New(t)
			s := mcpSession(t, &memoryStore{})
			s.Mediation.Store = pipeline.Journal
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
				s.Mediation.FailurePosture = mediation.FailOpen
			}
			if mode == "fail_closed" {
				s.Mediation.FailurePosture = mediation.FailClosed
				upstream = req.UpstreamNotCalled
				wantCalls = 0
			}
			if mode == "cancel_allow" || mode == "cancel_fail_open" {
				outcome = req.OutcomeDegraded
				upstream = req.UpstreamNotCalled
				wantCalls = 0
			}
			s.Mediation.CF = cfFunc(func(context.Context, cf.Request) (req.Action, error) {
				if mode == "cancel_allow" || mode == "cancel_fail_open" {
					cancel()
				}
				if action == req.ActionUnspecified {
					return action, status.Error(codes.Unavailable, "CF offline")
				}
				return action, nil
			})
			s.Peer = mcpExchangeFunc(func(context.Context, []byte, bool) ([]byte, error) {
				calls++
				return []byte(`{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"ok"}]}}`), nil
			})
			_, _ = s.Handle(ctx, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo"}}`))
			if calls != wantCalls {
				t.Fatalf("calls=%d want=%d", calls, wantCalls)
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
