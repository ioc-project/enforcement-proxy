// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshellmiddleware

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/structpb"

	ext "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/extensionv1"
	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditcodec"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type cfFunc func(context.Context, cf.Request) (req.Action, error)

func (f cfFunc) GetDisposition(c context.Context, r cf.Request) (req.Action, error) { return f(c, r) }
func (cfFunc) Close() error                                                         { return nil }

type recordStore struct {
	sync.Mutex
	values []req.Record
}

func (s *recordStore) Create(_ context.Context, r req.Record) error {
	s.Lock()
	defer s.Unlock()
	s.values = append(s.values, r)
	return nil
}
func (s *recordStore) all() []req.Record {
	s.Lock()
	defer s.Unlock()
	return append([]req.Record(nil), s.values...)
}

type activeGate struct{ revoked atomic.Bool }

func (g *activeGate) Check() error {
	if g.revoked.Load() {
		return runtimegate.ErrInactive
	}
	return nil
}
func (g *activeGate) Checkpoint() (uint64, error)  { return 1, g.Check() }
func (g *activeGate) CheckCheckpoint(uint64) error { return g.Check() }
func (g *activeGate) Grant() (runtimegate.State, error) {
	return runtimegate.State{Epoch: "epoch", Generation: "generation", Revision: 1, ExpiresAt: time.Now().Add(20 * time.Second)}, g.Check()
}

func fixture(t *testing.T, fn cfFunc) (*Handler, *recordStore, ed25519.PrivateKey, *activeGate) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	config := Config{GatewayID: "gateway", Audience: "audience", PublicKeyFile: "/public.pem", Activation: &runtimegate.Reference{Path: "/control", Epoch: "epoch", Generation: "generation"}, Sandboxes: []Sandbox{{ID: "sandbox", MASID: "canonical-mas", AgentID: "canonical-source", Routes: []Route{{Scheme: "https", Host: "model.example", Port: 443, Method: "POST", Path: "/v1/chat/completions", DestinationAgentID: "canonical-llm", Protocol: "llm", ItemKind: "l9_message", ActivityContext: "http"}}}}}
	if err := config.Validate(); err != nil {
		t.Fatal(err)
	}
	store, gate := new(recordStore), new(activeGate)
	h, err := newHandler(config, mediation.Service{CF: fn, Store: store, Capture: mediation.CapturePolicy{MaxBytes: 64, Redactors: []*regexp.Regexp{regexp.MustCompile("secret")}}}, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 4096, 40*time.Millisecond, gate)
	if err != nil {
		t.Fatal(err)
	}
	return h, store, key, gate
}
func token(key ed25519.PrivateKey, changes map[string]any) string {
	header, _ := json.Marshal(map[string]any{"alg": "EdDSA", "typ": "openshell-ext+jwt", "kid": "operator-key-id"})
	claims := map[string]any{"iss": "openshell-gateway:gateway", "aud": "audience", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(), "jti": "reusable-token-id", "sub": "spiffe://openshell/sandbox/sandbox", "caller_kind": "supervisor", "sandbox_id": "sandbox"}
	for k, v := range changes {
		claims[k] = v
	}
	raw, _ := json.Marshal(claims)
	message := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(raw)
	return message + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(message)))
}
func authContext(key ed25519.PrivateKey) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token(key, nil)))
}
func request(id string) *pb.HttpRequestEvaluation {
	return &pb.HttpRequestEvaluation{Phase: pb.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_PRE_CREDENTIALS, Context: &pb.RequestContext{SandboxId: "sandbox", RequestId: id, Sandbox: "untrusted-display-name"}, Target: &pb.HttpRequestTarget{Scheme: "https", Host: "model.example", Port: 443, Method: "POST", Path: "/v1/chat/completions"}, Headers: []*pb.HttpHeader{{Name: "traceparent", Value: "00-0123456789abcdef0123456789abcdef-1111111111111111-01"}, {Name: "content-type", Value: "application/json"}, {Name: "x-source-agent-id", Value: "forged"}}, Body: []byte(`{"message":"secret"}`)}
}

func TestReferenceOnlyAndHonestAuthorization(t *testing.T) {
	var calls int
	h, store, key, _ := fixture(t, func(_ context.Context, r cf.Request) (req.Action, error) {
		calls++
		if r.MASID != "canonical-mas" || r.SourceAgentID != "canonical-source" || r.DestinationAgentID != "canonical-llm" || r.SpanID != "1111111111111111" || r.Extra[cf.KeyAdapter] != cf.AdapterOpenShellMiddleware || r.Extra[cf.KeyTransport] != cf.TransportHTTP {
			t.Errorf("wrong bound reference: %+v", r)
		}
		for _, v := range r.Extra {
			if strings.Contains(v, "secret") {
				t.Error("plaintext in CF extra")
			}
		}
		return req.ActionAllow, nil
	})
	for _, id := range []string{"request-1", "request-2"} {
		result, err := h.EvaluateHttpRequest(authContext(key), request(id))
		if err != nil || result.Decision != pb.Decision_DECISION_ALLOW || result.HasBody || len(result.HeaderMutations) != 0 {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
	rows := store.all()
	if calls != 2 || len(rows) != 2 || rows[0].MiddlewareAuthorization.Context.EvaluationID == rows[1].MiddlewareAuthorization.Context.EvaluationID {
		t.Fatal("authorization reused")
	}
	for _, r := range rows {
		if r.AppliedOutcome != req.OutcomeUnspecified || r.UpstreamInvocation != req.UpstreamUnspecified || !r.SubmittedForm.Redacted {
			t.Fatalf("dishonest capture %+v", r)
		}
		if _, err := auditcodec.FromProto(auditcodec.ToProto(r)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNonAllowAndLateApprovalFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action req.Action
		err    error
		delay  time.Duration
	}{{"block", req.ActionBlock, nil, 0}, {"modify", req.ActionModify, nil, 0}, {"inject", req.ActionInject, nil, 0}, {"unavailable", req.ActionUnspecified, status.Error(codes.Unavailable, "down"), 0}, {"late", req.ActionAllow, nil, 60 * time.Millisecond}} {
		t.Run(tc.name, func(t *testing.T) {
			h, store, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { time.Sleep(tc.delay); return tc.action, tc.err })
			result, err := h.EvaluateHttpRequest(authContext(key), request("id"))
			if err != nil || result.Decision != pb.Decision_DECISION_DENY || len(h.pending) != 0 {
				t.Fatalf("failed open: %+v %v", result, err)
			}
			if _, err := auditcodec.FromProto(auditcodec.ToProto(store.all()[0])); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestJWTAndIdentityBinding(t *testing.T) {
	var calls atomic.Int32
	h, store, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { calls.Add(1); return req.ActionAllow, nil })
	for _, changes := range []map[string]any{{"iss": "other"}, {"aud": "other"}, {"aud": []string{"audience"}}, {"exp": 1}, {"iat": nil}, {"iat": time.Now().Add(-2 * time.Hour).Unix()}, {"sub": "other"}, {"jti": ""}, {"sandbox_id": "other"}, {"caller_kind": "gateway"}, {"nbf": time.Now().Add(time.Hour).Unix()}} {
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token(key, changes)))
		if _, err := h.EvaluateHttpRequest(ctx, request("id")); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("accepted forged claims %v: %v", changes, err)
		}
	}
	if _, err := h.EvaluateHttpRequest(context.Background(), request("id")); status.Code(err) != codes.Unauthenticated {
		t.Fatal(err)
	}
	_, wrong, _ := ed25519.GenerateKey(rand.Reader)
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token(wrong, nil)))
	if _, err := h.EvaluateHttpRequest(ctx, request("id")); status.Code(err) != codes.Unauthenticated {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid caller reached CF")
	}
	if len(store.all()) != 0 {
		t.Fatal("unverified identity produced trusted audit evidence")
	}
}

func TestManifestAndConfig(t *testing.T) {
	h, _, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	manifest, err := h.Describe(authContext(key), &pb.MiddlewareDescribeRequest{Gateway: &ext.PeerMetadata{ProtocolVersion: &ext.ProtocolVersion{Major: 1}}})
	if err != nil || len(manifest.Bindings) != 2 || manifest.ExpectedAudience != "audience" {
		t.Fatal(manifest, err)
	}
	config, _ := structpb.NewStruct(map[string]any{"allow": true})
	result, err := h.ValidateConfig(authContext(key), &pb.ValidateConfigRequest{Config: config})
	if err != nil || result.Valid {
		t.Fatal("workload selected a verdict")
	}
}

func TestInvalidCarrierRouteLimitAndCapacity(t *testing.T) {
	for _, tc := range []string{"missing", "duplicate", "malformed", "target", "body", "capacity", "deadline", "phase", "inactive", "canceled", "target control character"} {
		t.Run(tc, func(t *testing.T) {
			calls := 0
			h, store, key, gate := fixture(t, func(context.Context, cf.Request) (req.Action, error) { calls++; return req.ActionAllow, nil })
			in := request("id")
			ctx := authContext(key)
			switch tc {
			case "missing":
				in.Headers = in.Headers[1:]
			case "duplicate":
				in.Headers = append(in.Headers, in.Headers[0])
			case "malformed":
				in.Headers[0].Value = "bad"
			case "target":
				in.Target.Host = "other.example"
			case "target control character":
				in.Target.Path = "/bad\npath"
			case "body":
				in.Body = make([]byte, 4097)
			case "capacity":
				for i := 0; i < cap(h.slots); i++ {
					h.slots <- struct{}{}
				}
			case "deadline":
				in.Headers = append(in.Headers, &pb.HttpHeader{Name: "x-ioc-decision-deadline-ms", Value: "1"})
			case "phase":
				in.Phase = pb.SupervisorMiddlewarePhase_SUPERVISOR_MIDDLEWARE_PHASE_UNSPECIFIED
			case "inactive":
				gate.revoked.Store(true)
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := h.EvaluateHttpRequest(ctx, in)
			if err == nil && out.Decision == pb.Decision_DECISION_ALLOW {
				t.Fatal("invalid request allowed")
			}
			if calls != 0 {
				t.Fatal("invalid request reached CF")
			}
			rows := store.all()
			if len(rows) != 1 || rows[0].MiddlewareAuthorization == nil || rows[0].DegradationReason != "local_validation" || rows[0].ReturnedDisposition != req.ActionUnspecified || rows[0].AppliedOutcome != req.OutcomeUnspecified || rows[0].UpstreamInvocation != req.UpstreamUnspecified {
				t.Fatalf("missing or dishonest local rejection: %+v", rows)
			}
			if _, err := auditcodec.FromProto(auditcodec.ToProto(rows[0])); err != nil {
				t.Fatal(err)
			}
			if (tc == "body" || tc == "capacity" || tc == "inactive" || tc == "canceled" || tc == "deadline" || tc == "phase") && len(rows[0].SubmittedForm.Body) != 0 {
				t.Fatal("early admission failure captured a rejected body")
			}
		})
	}
}

func TestLeaseRevocationWhileCFIsHeld(t *testing.T) {
	var gate *activeGate
	h, _, key, g := fixture(t, func(context.Context, cf.Request) (req.Action, error) {
		gate.revoked.Store(true)
		return req.ActionAllow, nil
	})
	gate = g
	result, err := h.EvaluateHttpRequest(authContext(key), request("id"))
	if err != nil || result.Decision != pb.Decision_DECISION_DENY {
		t.Fatal(result, err)
	}
}

func TestNativeA2AAndMCPReferenceAndControl(t *testing.T) {
	for _, protocol := range []string{"a2a", "mcp"} {
		t.Run(protocol, func(t *testing.T) {
			calls := 0
			h, _, key, _ := fixture(t, func(_ context.Context, r cf.Request) (req.Action, error) {
				calls++
				if r.SpanID != "2222222222222222" || r.Extra[cf.KeyObserveEventID] != "event-1" {
					t.Fatal("transport span replaced native activity", r)
				}
				return req.ActionAllow, nil
			})
			r := &h.config.Sandboxes[0].Routes[0]
			r.Protocol = protocol
			r.ActivityContext = protocol + "_observe"
			in := request("id")
			parent := "00-0123456789abcdef0123456789abcdef-2222222222222222-01"
			if protocol == "a2a" {
				in.Body = []byte(fmt.Sprintf(`{"message":{"messageId":"m1","metadata":{"observe":{"traceparent":%q,"event.id":"event-1"}}}}`, parent))
			} else {
				r.ItemKind = "tool_call"
				r.JSONRPCMethods = []string{"tools/call"}
				in.Body = []byte(fmt.Sprintf(`{"method":"tools/call","id":1,"params":{"name":"tool","_meta":{"traceparent":%q,"event.id":"event-1"}}}`, parent))
			}
			out, err := h.EvaluateHttpRequest(authContext(key), in)
			if err != nil || out.Decision != pb.Decision_DECISION_ALLOW || calls != 1 {
				t.Fatal(out, err)
			}
			if protocol == "mcp" {
				control := *r
				control.Control = true
				control.JSONRPCMethods = []string{"initialize"}
				h.config.Sandboxes[0].Routes = append(h.config.Sandboxes[0].Routes, control)
				in.Context.RequestId = "control"
				in.Body = []byte(`{"method":"initialize"}`)
				out, err = h.EvaluateHttpRequest(authContext(key), in)
				if err != nil || out.ReasonCode != "protocol_control" || calls != 1 {
					t.Fatal(out, err)
				}
			}
		})
	}
}

func TestMCPDiscoveryBeforeBusinessActivation(t *testing.T) {
	calls := 0
	h, store, key, gate := fixture(t, func(context.Context, cf.Request) (req.Action, error) {
		calls++
		return req.ActionAllow, nil
	})
	gate.revoked.Store(true)
	control := h.config.Sandboxes[0].Routes[0]
	control.Protocol, control.ItemKind, control.ActivityContext = "mcp", "tool_call", "mcp_observe"
	control.Control = true
	control.JSONRPCMethods = []string{"server/discover", "initialize", "notifications/initialized", "tools/list", "ping"}
	business := control
	business.Control, business.JSONRPCMethods = false, []string{"tools/call"}
	h.config.Sandboxes[0].Routes = []Route{control, business}
	if err := h.config.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, method := range control.JSONRPCMethods {
		in := request(method)
		in.Body = []byte(fmt.Sprintf(`{"method":%q}`, method))
		out, err := h.EvaluateHttpRequest(authContext(key), in)
		if err != nil || out.Decision != pb.Decision_DECISION_ALLOW || out.ReasonCode != "protocol_control" {
			t.Fatal("registered discovery could not initialize before readiness", out, err)
		}
	}
	for _, method := range []string{"GET", "DELETE"} {
		transport := control
		transport.Method, transport.JSONRPCMethods = method, nil
		h.config.Sandboxes[0].Routes = append(h.config.Sandboxes[0].Routes, transport)
		if err := h.config.Validate(); err != nil {
			t.Fatal(err)
		}
		in := request(method)
		in.Target.Method, in.Body = method, nil
		out, err := h.EvaluateHttpRequest(authContext(key), in)
		if err != nil || out.Decision != pb.Decision_DECISION_ALLOW || out.ReasonCode != "protocol_control" {
			t.Fatal("registered stream/session control rejected", out, err)
		}
		in.Body = []byte(`{"method":"tools/call"}`)
		if out, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || out.Decision != pb.Decision_DECISION_DENY || calls != 0 {
			t.Fatal("message-bearing control request bypassed authorization", out, err)
		}
	}
	if calls != 0 || len(store.all()) != 2 {
		t.Fatal("discovery was represented as a CF authorization")
	}
	in := request("business")
	in.Body = []byte(`{"method":"tools/call"}`)
	if _, err := h.EvaluateHttpRequest(authContext(key), in); status.Code(err) != codes.Unavailable || calls != 0 {
		t.Fatal("inactive business request bypassed activation", err, calls)
	}
	in.Body = []byte(`{"method":"initialize"}`)
	ctx, cancel := context.WithCancel(authContext(key))
	cancel()
	if _, err := h.EvaluateHttpRequest(ctx, in); status.Code(err) != codes.DeadlineExceeded {
		t.Fatal("canceled discovery was admitted", err)
	}
	if _, err := h.EvaluateHttpRequest(context.Background(), in); status.Code(err) != codes.Unauthenticated {
		t.Fatal("discovery bypassed authentication", err)
	}
	in.Target.Host = "unregistered.example"
	if out, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || out.Decision != pb.Decision_DECISION_DENY {
		t.Fatal("discovery bypassed its exact route", out, err)
	}
}

func TestMCPControlConfigurationCannotAdmitBusinessOrArbitraryHTTP(t *testing.T) {
	for _, method := range []string{"POST", "GET", "DELETE", "PUT"} {
		for _, rpc := range [][]string{nil, {"tools/call"}, {"unknown"}} {
			h, _, _, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
			r := &h.config.Sandboxes[0].Routes[0]
			r.Protocol, r.ItemKind, r.ActivityContext = "mcp", "tool_call", "mcp_observe"
			r.Control, r.Method, r.JSONRPCMethods = true, method, rpc
			valid := (method == "GET" || method == "DELETE") && len(rpc) == 0
			if err := h.config.Validate(); (err == nil) != valid {
				t.Fatalf("unexpected control validation: method=%s rpc=%v err=%v", method, rpc, err)
			}
		}
	}
}

func TestConcurrentCorrelation(t *testing.T) {
	h, store, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, err := h.EvaluateHttpRequest(authContext(key), request(fmt.Sprint(i)))
			if err != nil || out.Decision != pb.Decision_DECISION_ALLOW {
				t.Error(out, err)
			}
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, r := range store.all() {
		id := r.MiddlewareAuthorization.Context.EvaluationID
		if seen[id] {
			t.Fatal("crossed evaluations")
		}
		seen[id] = true
	}
	if len(seen) != 8 {
		t.Fatal(len(seen))
	}
}

func TestStreamingResponsePassesThroughAndLinks(t *testing.T) {
	h, store, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	in := request("response-id")
	if _, err := h.EvaluateHttpRequest(authContext(key), in); err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterHttpResponsePreReturnServer(server, h)
	go server.Serve(listener)
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///test", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(metadata.NewOutgoingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token(key, nil))), time.Second)
	defer cancel()
	stream, err := pb.NewHttpResponsePreReturnClient(conn).Evaluate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = stream.Send(&pb.HttpResponseEvent{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 200, MaxPayloadBytes: 4096, PermittedBodyModes: []pb.HttpResponseBodyMode{pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES}}}}); err != nil {
		t.Fatal(err)
	}
	if result, err := stream.Recv(); err != nil || result.GetPreflightResult().GetInspect().BodyMode != pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES {
		t.Fatal(result, err)
	}
	for i, body := range []string{"first ", "secret"} {
		if err = stream.Send(&pb.HttpResponseEvent{Event: &pb.HttpResponseEvent_Body{Body: &pb.HttpResponseBodyUnit{Sequence: uint64(i + 1), Payload: &pb.HttpResponseBodyUnit_Data{Data: []byte(body)}, EndOfStream: i == 1}}}); err != nil {
			t.Fatal(err)
		}
		result, err := stream.Recv()
		if err != nil || result.GetBodyResult().GetPassThrough() == nil {
			t.Fatal(result, err)
		}
	}
	if err = stream.Send(&pb.HttpResponseEvent{Event: &pb.HttpResponseEvent_SessionEnd{SessionEnd: &pb.MiddlewareSessionEnd{Reason: pb.MiddlewareSessionEndReason_MIDDLEWARE_SESSION_END_REASON_NORMAL}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Recv(); err != io.EOF {
		t.Fatal(err)
	}
	rows := store.all()
	if len(rows) != 2 {
		t.Fatal(len(rows))
	}
	response := rows[1].MiddlewareResponseObservation
	if response == nil || response.AuthorizationRecordID != rows[0].ID || !response.StreamComplete || !response.BodyObserved || string(response.ResponseForm.Body) != "first [REDACTED]" || response.StatusCode != 200 {
		t.Fatalf("incorrect response %+v", response)
	}
	if _, err := auditcodec.FromProto(auditcodec.ToProto(rows[1])); err != nil {
		t.Fatal(err)
	}
}

type responseFixture struct {
	grpc.ServerStream
	ctx      context.Context
	events   []*pb.HttpResponseEvent
	sent     []*pb.HttpResponseEventResult
	heldOpen bool
}

func (s *responseFixture) Context() context.Context { return s.ctx }
func (s *responseFixture) Send(result *pb.HttpResponseEventResult) error {
	s.sent = append(s.sent, result)
	return nil
}
func (s *responseFixture) Recv() (*pb.HttpResponseEvent, error) {
	if len(s.events) == 0 {
		if s.heldOpen {
			return nil, errors.New("unexpected read from held-open control stream")
		}
		return nil, io.EOF
	}
	event := s.events[0]
	s.events = s.events[1:]
	return event, nil
}

func TestUnlinkedControlStreamsAndCaptureOverflowPassWithoutObservation(t *testing.T) {
	h, store, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	business := h.config.Sandboxes[0].Routes[0]
	control := business
	control.Protocol, control.Control, control.Method = "mcp", true, "GET"
	h.config.Sandboxes[0].Routes = append(h.config.Sandboxes[0].Routes, control)
	for i := 0; i < cap(h.responseSlots)+1; i++ {
		in := request(fmt.Sprintf("control-%d", i))
		in.Target.Method = "GET"
		in.Body = nil
		if result, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || result.ReasonCode != "protocol_control" {
			t.Fatal("control request not admitted", result, err)
		}
		stream := &responseFixture{ctx: authContext(key), heldOpen: true, events: []*pb.HttpResponseEvent{
			{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 200,
				MaxPayloadBytes: 4096, PermittedBodyModes: []pb.HttpResponseBodyMode{pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES}}}},
		}}
		if err := h.Evaluate(stream); err != nil || len(stream.sent) != 1 || stream.sent[0].GetPreflightResult().GetSkip() == nil || len(h.responseSlots) != 0 {
			t.Fatal("unlinked SSE control acquired capture capacity or awaited its body", err)
		}
	}
	if len(store.all()) != 0 {
		t.Fatal("unlinked control fabricated an execution observation")
	}
	if h.responseDiagnostics.totals[responseUnlinked] != 0 || h.responseDiagnostics.totals[responseControlSkip] != uint64(cap(h.responseSlots)+1) {
		t.Fatal("intentional control skips counted as observation loss")
	}
	in := request("business")
	if _, err := h.EvaluateHttpRequest(authContext(key), in); err != nil {
		t.Fatal(err)
	}
	for range cap(h.responseSlots) {
		h.responseSlots <- struct{}{}
	}
	stream := &responseFixture{ctx: authContext(key), heldOpen: true, events: []*pb.HttpResponseEvent{
		{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 200,
			MaxPayloadBytes: 4096, PermittedBodyModes: []pb.HttpResponseBodyMode{pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_STREAM_BYTES}}}},
	}}
	if err := h.Evaluate(stream); err != nil || len(stream.sent) != 1 || stream.sent[0].GetPreflightResult().GetSkip() == nil || len(store.all()) != 1 {
		t.Fatal("best-effort capture overflow failed a response or fabricated completion", err)
	}
	if h.responseDiagnostics.totals[responseCapacityFull] != 1 {
		t.Fatal("capture saturation has no diagnostic")
	}
}

func TestHeadersOnlyResponseAndIndependentCapacity(t *testing.T) {
	h, store, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	in := request("headers-only")
	// An occupied response pool cannot prevent a new authorization.
	for range cap(h.responseSlots) {
		h.responseSlots <- struct{}{}
	}
	if result, err := h.EvaluateHttpRequest(authContext(key), in); err != nil || result.Decision != pb.Decision_DECISION_ALLOW {
		t.Fatal(result, err)
	}
	for range cap(h.responseSlots) {
		<-h.responseSlots
	}
	// Equally, occupied authorization slots cannot drop an observed response.
	for range cap(h.slots) {
		h.slots <- struct{}{}
	}
	stream := &responseFixture{ctx: authContext(key), events: []*pb.HttpResponseEvent{
		{Event: &pb.HttpResponseEvent_Preflight{Preflight: &pb.HttpResponsePreflight{Context: in.Context, Target: in.Target, StatusCode: 204, PermittedBodyModes: []pb.HttpResponseBodyMode{pb.HttpResponseBodyMode_HTTP_RESPONSE_BODY_MODE_HEADERS_ONLY}}}},
		{Event: &pb.HttpResponseEvent_SessionEnd{SessionEnd: &pb.MiddlewareSessionEnd{Reason: pb.MiddlewareSessionEndReason_MIDDLEWARE_SESSION_END_REASON_NORMAL}}},
	}}
	if err := h.Evaluate(stream); err != nil {
		t.Fatal(err)
	}
	rows := store.all()
	if len(rows) != 2 || rows[1].MiddlewareResponseObservation.StreamComplete || rows[1].MiddlewareResponseObservation.BodyObserved {
		t.Fatal("headers-only observation claimed body completion")
	}
	if _, err := auditcodec.FromProto(auditcodec.ToProto(rows[1])); err != nil {
		t.Fatal(err)
	}
}

func TestRepeatedRequestIDRemainsAmbiguous(t *testing.T) {
	h, _, key, _ := fixture(t, func(context.Context, cf.Request) (req.Action, error) { return req.ActionAllow, nil })
	for range 3 {
		if _, err := h.EvaluateHttpRequest(authContext(key), request("same-id")); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, linked := h.take("sandbox", "same-id"); linked {
			t.Fatal("ambiguous response linked")
		}
	}
	if _, err := h.EvaluateHttpRequest(authContext(key), request("same-id")); err != nil {
		t.Fatal(err)
	}
	if _, linked := h.take("sandbox", "same-id"); linked {
		t.Fatal("reuse cleared ambiguity marker")
	}
}
