package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

const trace = "0123456789abcdef0123456789abcdef"
const span = "0123456789abcdef"

func request() *cev1.EvaluateRequest {
	return &cev1.EvaluateRequest{MasId: "mas", SourceAgentId: "moderator", DestinationAgentId: "schedule", TraceId: trace, SpanId: span}
}

// An always-ALLOW implementation or ignored MAS scope must fail this test.
func TestEvaluateReferencePolicy(t *testing.T) {
	p := policy{Rules: []rule{{ID: "DELEGATION", Effect: "ALLOW", Reason: "Approved delegation", Sources: []string{"moderator"}, Destinations: []string{"schedule"}}, {ID: "QUARANTINE", Effect: "DENY", Reason: "Agent suspended", Destinations: []string{"concierge"}}}}
	s := engine{policy: p, masID: func() (string, error) { return "mas", nil }}
	for _, tc := range []struct {
		dest, mas string
		outcome   cev1.Decision
		check     string
	}{{"schedule", "mas", cev1.Decision_DECISION_ALLOW, "DELEGATION"}, {"concierge", "mas", cev1.Decision_DECISION_DENY, "QUARANTINE"}, {"external", "mas", cev1.Decision_DECISION_DENY, "DEFAULT_DENY"}, {"schedule", "other", cev1.Decision_DECISION_DENY, "MAS_SCOPE"}} {
		r := request()
		r.DestinationAgentId = tc.dest
		r.MasId = tc.mas
		got, err := s.Evaluate(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		if got.Outcome != tc.outcome || got.ChecksRun[0].CheckId != tc.check || got.TraceId != trace || got.ContextSufficiency != cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC {
			t.Fatalf("%s/%s: %+v", tc.dest, tc.mas, got)
		}
		if got.Outcome == cev1.Decision_DECISION_DENY && got.DenialReason == cev1.DenialReason_DENIAL_REASON_UNSPECIFIED {
			t.Fatal("deny lacks reason")
		}
	}
	r := request()
	r.SpanId = ""
	if _, err := s.Evaluate(context.Background(), r); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid reference: %v", err)
	}
}

// Store failures must not become successful authorization; scope must reach OXP unchanged.
func TestEvaluateCognitionStore(t *testing.T) {
	for _, fail := range []bool{false, true} {
		writes := 0
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/cognition-store/findings" {
				t.Errorf("path %s", r.URL.Path)
			}
			if r.Method == "GET" {
				if r.URL.Query().Get("mas_id") != "mas" || r.URL.Query().Get("trace_id") != trace || r.URL.Query().Get("session_id") != "" {
					t.Errorf("query %s", r.URL.RawQuery)
				}
				w.Write([]byte(`{"findings":[],"context_complete":true}`))
				return
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["mas_id"] != "mas" || body["trace_id"] != trace || body["outcome"] != "ALLOW" || body["finding_id"] == "" {
				t.Errorf("finding %+v", body)
			}
			writes++
			if fail {
				w.WriteHeader(503)
				return
			}
			w.Write([]byte(`{"success":true}`))
		}))
		s := engine{policy: policy{Rules: []rule{{ID: "OK", Effect: "ALLOW", Reason: "approved", Sources: []string{"moderator"}}}}, masID: func() (string, error) { return "mas", nil }, store: &storeClient{base: api.URL, client: api.Client()}}
		got, err := s.Evaluate(context.Background(), request())
		if fail && status.Code(err) != codes.Unavailable {
			t.Fatalf("store failure: %v", err)
		}
		if !fail && (err != nil || got.Outcome != cev1.Decision_DECISION_ALLOW) {
			t.Fatalf("%+v %v", got, err)
		}
		if writes != 1 {
			t.Fatalf("writes=%d", writes)
		}
		api.Close()
	}
}

func TestPolicyRejectsUnsafeConfiguration(t *testing.T) {
	for _, body := range []string{`{"rules":[]}`, `{"rules":[{"id":"X","effect":"ALLOW","reason":"all"}]}`, `{"rules":[{"id":"X","effect":"ALLOW","reason":"ok","sources":["moderator"]}],"content":true}`} {
		if _, err := decodePolicy(strings.NewReader(body)); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

// A callback from another service, or another span in the trace, must never correlate.
func TestInboxScopeAndExactReference(t *testing.T) {
	i := newInbox("noa", 2)
	send := func(service, sid string) int {
		body := `{"type":"a2a.message.sent","time":"2026-10-13T10:00:00Z","session":{"id":"native-uuid","sequence":1},"source":{"service_name":"` + service + `"},"correlation":{"trace_id":"` + trace + `","span_id":"` + sid + `"},"data":{"message":{"id":"m1"}}}`
		w := httptest.NewRecorder()
		i.receive(w, httptest.NewRequest("POST", "/events", strings.NewReader(body)))
		return w.Code
	}
	if got := send("other", span); got != 403 {
		t.Fatalf("scope: %d", got)
	}
	if got := send("noa", span); got != 202 {
		t.Fatalf("callback: %d", got)
	}
	send("noa", span)
	if len(i.lookup(trace, span)) != 1 || len(i.lookup(trace, "fedcba9876543210")) != 0 {
		t.Fatal("dedup or exact span correlation broken")
	}
	send("noa", "fedcba9876543210")
	send("noa", "1111111111111111")
	if len(i.lookup(trace, span)) != 0 {
		t.Fatal("capacity exceeded")
	}
}

func TestRegistrationConflictUpdatesEndpoint(t *testing.T) {
	patched, beat := false, false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/cognition-engine":
			w.WriteHeader(409)
			w.Write([]byte(`{"detail":{"existing_ce_id":"ce-1"}}`))
		case "PATCH /api/cognition-engine/ce-1":
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			patched = b["base_url"] == "poc-ce:18001"
			w.Write([]byte(`{"ce_id":"ce-1"}`))
		case "PUT /api/cognition-engine/ce-1/heartbeat":
			beat = true
			w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	l := lifecycle{base: api.URL, address: "poc-ce:18001", name: "poc-ce", client: api.Client()}
	id, err := l.register(context.Background())
	if err != nil || id != "ce-1" || !patched {
		t.Fatalf("register %s %v patched=%v", id, err, patched)
	}
	if err := l.heartbeat(context.Background(), id); err != nil || !beat {
		t.Fatalf("heartbeat %v", err)
	}
}

// The published CF contract must preserve span_id, and DENY wins over allowlist order.
func TestOfficialRPCDenyPrecedence(t *testing.T) {
	s := &engine{policy: policy{Rules: []rule{{ID: "OK", Effect: "ALLOW", Reason: "approved", Sources: []string{"moderator"}}, {ID: "SUSPENDED", Effect: "DENY", Reason: "Temporarily suspended agent", Destinations: []string{"schedule"}}}}, masID: func() (string, error) { return "mas", nil }}
	listener := bufconn.Listen(1024 * 1024)
	g := grpc.NewServer()
	cev1.RegisterCognitionEngineServer(g, s)
	go g.Serve(listener)
	defer g.Stop()
	conn, err := grpc.NewClient("passthrough:///ce", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := cev1.NewCognitionEngineClient(conn)
	got, err := client.Evaluate(context.Background(), request())
	if err != nil || got.Outcome != cev1.Decision_DECISION_DENY || got.ChecksRun[0].CheckId != "SUSPENDED" {
		t.Fatalf("wire: %+v %v", got, err)
	}
	r := request()
	r.SpanId = ""
	if _, err := client.Evaluate(context.Background(), r); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("span reference lost: %v", err)
	}
}

func TestStoreReadFailureAndCancellation(t *testing.T) {
	for _, body := range []string{`{}`, `not-json`} {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" {
				t.Error("write after failed read")
			}
			w.Write([]byte(body))
		}))
		s := engine{policy: policy{Rules: []rule{{ID: "OK", Effect: "ALLOW", Sources: []string{"moderator"}}}}, masID: func() (string, error) { return "mas", nil }, store: &storeClient{base: api.URL, client: api.Client()}}
		if _, err := s.Evaluate(context.Background(), request()); status.Code(err) != codes.Unavailable {
			t.Fatalf("read failure: %v", err)
		}
		api.Close()
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer api.Close()
	s := engine{masID: func() (string, error) { return "mas", nil }, store: &storeClient{base: api.URL, client: api.Client()}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := s.Evaluate(ctx, request())
	if status.Code(err) != codes.DeadlineExceeded || time.Since(started) > time.Second {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestForeignMASDoesNotAccessStore(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("out-of-scope MAS accessed Cognition Store")
		w.WriteHeader(403)
	}))
	defer api.Close()
	s := engine{masID: func() (string, error) { return "mas", nil }, store: &storeClient{base: api.URL, client: api.Client()}}
	r := request()
	r.MasId = "foreign"
	got, err := s.Evaluate(context.Background(), r)
	if err != nil || got.Outcome != cev1.Decision_DECISION_DENY || got.ChecksRun[0].CheckId != "MAS_SCOPE" {
		t.Fatalf("scope decision %+v %v", got, err)
	}
}

func TestContentRulesDoNotChangeReferenceDecision(t *testing.T) {
	p, err := decodePolicy(strings.NewReader(`{"rules":[{"id":"APPROVED","effect":"ALLOW","reason":"approved route","sources":["moderator"],"destinations":["schedule"]}],"content_rules":[{"id":"SENSITIVE","reason":"No secret export","pattern":"password","destinations":["schedule"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	s := engine{policy: p, masID: func() (string, error) { return "mas", nil }}
	got, err := s.Evaluate(context.Background(), request())
	if err != nil || got.Outcome != cev1.Decision_DECISION_ALLOW || got.ChecksRun[0].CheckId != "APPROVED" {
		t.Fatalf("content rule changed the identity decision: %+v %v", got, err)
	}
	info, _ := s.GetInfo(context.Background(), &cev1.GetInfoRequest{})
	for _, id := range info.EnabledChecks {
		if id == "SENSITIVE" {
			t.Fatal("content rule advertised by the identity layer")
		}
	}
}

func TestLifecycleHealthFollowsCFNHealthEndpoint(t *testing.T) {
	status := http.StatusServiceUnavailable
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/internal/diagnostics/health" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	l := lifecycle{base: server.URL, client: server.Client()}
	if l.healthy(context.Background()) {
		t.Fatal("an unhealthy CFN was reported healthy")
	}
	status = http.StatusOK
	if !l.healthy(context.Background()) {
		t.Fatal("a healthy CFN was reported unhealthy")
	}
	server.Close()
	if l.healthy(context.Background()) {
		t.Fatal("an unreachable CFN was reported healthy")
	}
}
