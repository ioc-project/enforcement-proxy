package shadihooks

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type fakeCF struct {
	action req.Action
	err    error
	wait   bool
	mu     sync.Mutex
	calls  []cf.Request
}

func (f *fakeCF) Close() error { return nil }
func (f *fakeCF) GetDisposition(ctx context.Context, r cf.Request) (req.Action, error) {
	f.mu.Lock()
	f.calls = append(f.calls, r)
	f.mu.Unlock()
	if f.wait {
		<-ctx.Done()
		return req.ActionUnspecified, ctx.Err()
	}
	return f.action, f.err
}

type memoryJournal struct {
	mu      sync.Mutex
	records []req.Record
}

func (j *memoryJournal) Create(_ context.Context, r req.Record) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.records = append(j.records, r)
	return nil
}
func ptr(s string) *string { return &s }
func config() Config {
	return Config{
		Bridges: []Bridge{
			{CertificateURI: "spiffe://demo/a", MASID: "mas", AgentID: "agent-a", LocalAgent: "a", DID: "did:key:a", SLIMName: "demo/mas/a"},
			{CertificateURI: "spiffe://demo/b", MASID: "mas", AgentID: "agent-b", LocalAgent: "b", DID: "did:key:b", SLIMName: "demo/mas/b"},
		}, Routes: []Route{{Source: "a", Destination: "b"}},
	}
}
func event(point string) Request {
	r := Request{EvaluationID: point + "-message", Point: point, MessageID: "message", CorrelationID: ptr("00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"), LocalAgent: "a", Peer: ptr("did:key:b")}
	if point == "receiver" {
		r.LocalAgent = "b"
		r.Peer = ptr("did:key:a")
		r.VerifiedSenderDID = ptr("did:key:a")
		r.Payload = ptr("verified plaintext")
	}
	return r
}
func authenticated(r *http.Request, local string) {
	u, _ := url.Parse("spiffe://demo/" + local)
	cert := &x509.Certificate{URIs: []*url.URL{u}}
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
}
func invoke(t *testing.T, h http.Handler, e Request) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "https://hooks/evaluate", bytes.NewReader(b))
	authenticated(r, e.LocalAgent)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func setup(t *testing.T, f *fakeCF) (*Handler, *memoryJournal) {
	t.Helper()
	j := &memoryJournal{}
	h, err := NewHandler(config(), mediation.Service{CF: f, Store: j, Capture: mediation.CapturePolicy{MaxBytes: 8}}, 1024, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return h, j
}

func TestDecisionsUseSharedCoreAndAuthorizationEvidence(t *testing.T) {
	for _, point := range []string{"sender", "receiver"} {
		for _, tc := range []struct {
			name     string
			action   req.Action
			err      error
			wait     bool
			status   int
			decision string
		}{
			{"allow", req.ActionAllow, nil, false, 200, "allow"},
			{"block", req.ActionBlock, nil, false, 200, "deny"},
			{"outage", req.ActionUnspecified, errors.New("offline"), false, 503, "deny"},
			{"timeout", req.ActionUnspecified, nil, true, 503, "deny"},
			{"modify", req.ActionModify, nil, false, 503, "deny"},
			{"inject", req.ActionInject, nil, false, 503, "deny"},
			{"unspecified", req.ActionUnspecified, nil, false, 503, "deny"},
			{"unknown", req.Action("future"), nil, false, 503, "deny"},
		} {
			t.Run(point+"/"+tc.name, func(t *testing.T) {
				f := &fakeCF{action: tc.action, err: tc.err, wait: tc.wait}
				h, j := setup(t, f)
				if tc.wait {
					h.timeout = 20 * time.Millisecond
				}
				w := invoke(t, h, event(point))
				var response Response
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if w.Code != tc.status || response.Decision != tc.decision {
					t.Fatalf("response %d %s", w.Code, w.Body)
				}
				if len(f.calls) != 1 || len(j.records) != 1 {
					t.Fatal("expected one evaluation and one record")
				}
				call := f.calls[0]
				if call.TraceID != "0123456789abcdef0123456789abcdef" || call.SpanID != "0123456789abcdef" || j.records[0].SpanID != call.SpanID {
					t.Fatalf("lost protected activity reference: %+v", call)
				}
				r := j.records[0]
				if call.SourceAgentID != "agent-a" || call.DestinationAgentID != "agent-b" || call.Extra[cf.KeySHADIPoint] != point || call.Extra[cf.KeyAdapter] != cf.AdapterSHADIHooks {
					t.Fatalf("incorrect resolution: %+v", call)
				}
				if _, ok := call.Extra[cf.KeySLIMSessionID]; ok {
					t.Fatal("fabricated session ID")
				}
				if len(call.Extra) != 6 || call.Extra[cf.KeyItemKind] != cf.ItemKindL9Message {
					t.Fatalf("unexpected CF metadata (plaintext must stay out): %+v", call.Extra)
				}
				if r.Authorization == nil || r.Authorization.Point != point || r.UpstreamInvocation != req.UpstreamUnspecified || r.AppliedOutcome != req.OutcomeUnspecified {
					t.Fatalf("not authorization-only: %+v", r)
				}
				if _, err := auditcodec.FromProto(auditcodec.ToProto(r)); err != nil {
					t.Fatalf("journal would reject evidence: %v", err)
				}
				if point == "sender" && len(r.SubmittedForm.Body) != 0 {
					t.Fatal("sender claimed plaintext")
				}
				if point == "receiver" && (!r.SubmittedForm.Truncated || len(r.SubmittedForm.Body) != 8) {
					t.Fatal("capture policy not applied")
				}
			})
		}
	}
}

func TestIdentityAndInputRejectionsNeverCallCF(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*http.Request, *Request)
		raw    string
		status int
	}{
		{"no mTLS", func(r *http.Request, _ *Request) { r.TLS = nil }, "", 403},
		{"unverified", func(r *http.Request, _ *Request) { r.TLS.VerifiedChains = nil }, "", 403},
		{"unknown cert", func(r *http.Request, _ *Request) { authenticated(r, "unknown") }, "", 403},
		{"spoof local", func(_ *http.Request, e *Request) { e.LocalAgent = "b" }, "", 403},
		{"spoof peer", func(_ *http.Request, e *Request) { e.Peer = ptr("did:key:unknown") }, "", 403},
		{"sender payload", func(_ *http.Request, e *Request) { e.Payload = ptr("hidden") }, "", 400},
		{"unverified receiver", func(r *http.Request, e *Request) {
			*e = event("receiver")
			authenticated(r, "b")
			e.VerifiedSenderDID = ptr("did:key:forged")
		}, "", 400},
		{"trace absent", func(_ *http.Request, e *Request) { e.CorrelationID = nil }, "", 400},
		{"legacy trace only", func(_ *http.Request, e *Request) { e.CorrelationID = ptr("0123456789abcdef0123456789abcdef") }, "", 400},
		{"span zero", func(_ *http.Request, e *Request) {
			e.CorrelationID = ptr("00-0123456789abcdef0123456789abcdef-0000000000000000-01")
		}, "", 400},
		{"trace zero", func(_ *http.Request, e *Request) { e.CorrelationID = ptr(strings.Repeat("0", 32)) }, "", 400},
		{"wrong point", func(_ *http.Request, e *Request) { e.Point = "after" }, "", 400},
		{"evaluation binding", func(_ *http.Request, e *Request) { e.EvaluationID = "another" }, "", 400},
		{"malformed", func(*http.Request, *Request) {}, "{", 400},
		{"unknown field", func(*http.Request, *Request) {}, `{"extra":"field"}`, 400},
		{"oversize", func(*http.Request, *Request) {}, `{"payload":"` + strings.Repeat("x", 2048) + `"}`, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeCF{action: req.ActionAllow}
			h, _ := setup(t, f)
			e := event("sender")
			r := httptest.NewRequest("POST", "https://hooks/evaluate", nil)
			authenticated(r, "a")
			tc.mutate(r, &e)
			b, _ := json.Marshal(e)
			if tc.raw != "" {
				b = []byte(tc.raw)
			}
			r.Body = ioBody(b)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || len(f.calls) != 0 {
				t.Fatalf("status %d calls %d: %s", w.Code, len(f.calls), w.Body)
			}
		})
	}
}

func TestRouteDenialIsRecordedWithoutCF(t *testing.T) {
	f := &fakeCF{action: req.ActionAllow}
	h, j := setup(t, f)
	e := event("sender")
	e.LocalAgent = "b"
	e.Peer = ptr("did:key:a")
	w := invoke(t, h, e)
	if w.Code != 503 || len(f.calls) != 0 || len(j.records) != 1 || j.records[0].DegradationReason != "local_validation" {
		t.Fatalf("route bypass: %d %+v", w.Code, j.records)
	}
	if _, err := auditcodec.FromProto(auditcodec.ToProto(j.records[0])); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentCorrelation(t *testing.T) {
	f := &fakeCF{action: req.ActionAllow}
	h, j := setup(t, f)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e := event("sender")
			e.CorrelationID = ptr(fmt.Sprintf("00-%032x-%016x-01", i+1, i+1))
			e.MessageID = fmt.Sprint(i)
			e.EvaluationID = "sender-" + e.MessageID
			if w := invoke(t, h, e); w.Code != 200 {
				t.Errorf("status %d", w.Code)
			}
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, r := range j.records {
		if seen[r.TraceID] {
			t.Fatal("duplicate trace")
		}
		seen[r.TraceID] = true
		if r.Authorization.EvaluationID != "sender-"+r.Authorization.MessageID {
			t.Fatal("crossed request")
		}
	}
	if len(seen) != 20 {
		t.Fatal("lost requests")
	}
}

func TestFailOpenConfigurationRejected(t *testing.T) {
	_, err := NewHandler(config(), mediation.Service{CF: &fakeCF{}, Store: &memoryJournal{}, FailurePosture: mediation.FailOpen}, 1024, time.Second)
	if err == nil {
		t.Fatal("fail_open accepted")
	}
}

func TestReceiverUsesSharedRedactionAndCancelledAllowDoesNotContinue(t *testing.T) {
	f := &fakeCF{action: req.ActionAllow}
	h, j := setup(t, f)
	h.core.Capture = mediation.CapturePolicy{MaxBytes: 64, Redactors: []*regexp.Regexp{regexp.MustCompile("secret-value")}}
	e := event("receiver")
	e.Payload = ptr("verified secret-value")
	b, _ := json.Marshal(e)
	r := httptest.NewRequest("POST", "https://hooks/evaluate", bytes.NewReader(b))
	authenticated(r, "b")
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r.WithContext(ctx))
	if w.Code != 503 || len(j.records) != 1 {
		t.Fatalf("cancelled allow continued: %d", w.Code)
	}
	record := j.records[0]
	if string(record.SubmittedForm.Body) != "verified [REDACTED]" || !record.SubmittedForm.Redacted || record.ReturnedDisposition != req.ActionAllow || record.DegradationReason == "" {
		t.Fatalf("lost redaction or returned CF disposition: %+v", record)
	}
	if _, err := auditcodec.FromProto(auditcodec.ToProto(record)); err != nil {
		t.Fatal(err)
	}
}

func ioBody(b []byte) io.ReadCloser { return io.NopCloser(bytes.NewReader(b)) }
