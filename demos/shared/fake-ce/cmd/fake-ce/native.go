package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// One explicit mapping binds fabric identities to the native application's
// service, agent names and HttpA2AMessenger.send argument shape.
type nativeScope struct{ MAS, Source, Destination, Service, SourceName, TargetName, Tool string }
type nativeResolver struct {
	inbox   *eventInbox
	api     string
	scope   nativeScope
	scopes  []nativeScope
	masFile string
}

func (n *nativeResolver) selectScope(destination string) (nativeScope, bool) {
	if len(n.scopes) == 0 {
		return n.scope, destination == n.scope.Destination
	}
	for _, scope := range n.scopes {
		if scope.Destination == destination {
			return scope, true
		}
	}
	return nativeScope{}, false
}

func (n *nativeResolver) masID() (string, error) {
	if n.masFile != "" {
		b, err := os.ReadFile(n.masFile)
		if err != nil || strings.TrimSpace(string(b)) == "" {
			return "", nativeError(oxp.LookupMissing, "registered MAS identity not ready")
		}
		return strings.TrimSpace(string(b)), nil
	}
	return n.scope.MAS, nil
}

func nativeError(kind oxp.LookupErrorKind, reason string) error {
	return &oxp.LookupError{Kind: kind, Err: fmt.Errorf("%s", reason)}
}

func (n *nativeResolver) lookup(ctx context.Context, r *cev1.EvaluateRequest) (string, error) {
	scope, ok := n.selectScope(r.DestinationAgentId)
	if !ok {
		return "", nativeError(oxp.LookupScopeMismatch, "native destination mapping missing")
	}
	mas, err := n.masID()
	if err != nil {
		return "", err
	}
	scope.MAS = mas
	if !validEventID(r.TraceId, 32) || !validEventID(r.SpanId, 16) {
		return "", nativeError(oxp.LookupInvalidReference, "invalid native reference")
	}
	if r.MasId != scope.MAS || r.SourceAgentId != scope.Source || r.DestinationAgentId != scope.Destination {
		return "", nativeError(oxp.LookupScopeMismatch, "native fabric identity mismatch")
	}
	n.inbox.mu.Lock()
	events := append([]json.RawMessage(nil), n.inbox.events...)
	n.inbox.mu.Unlock()
	session, message := "", ""
	for _, body := range events {
		var e struct {
			Type    string `json:"type"`
			Session struct {
				ID string `json:"id"`
			} `json:"session"`
			Source struct {
				Service string `json:"service_name"`
			} `json:"source"`
			Correlation struct {
				Trace   string `json:"trace_id"`
				Span    string `json:"span_id"`
				Message string `json:"message_id"`
			} `json:"correlation"`
			Data struct {
				Source string `json:"source_agent"`
				Target string `json:"target_agent"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &e) != nil || e.Type != "a2a.message.sent" || e.Correlation.Trace != r.TraceId || e.Correlation.Span != r.SpanId {
			continue
		}
		if e.Source.Service != scope.Service || e.Data.Source != scope.SourceName || e.Data.Target != scope.TargetName || e.Correlation.Message == "" {
			return "", nativeError(oxp.LookupScopeMismatch, "native event scope mismatch")
		}
		if session != "" && (session != e.Session.ID || message != e.Correlation.Message) {
			return "", nativeError(oxp.LookupAmbiguous, "ambiguous native reference")
		}
		session, message = e.Session.ID, e.Correlation.Message
	}
	if session == "" {
		return "", nativeError(oxp.LookupMissing, "exact native sent event not received")
	}
	prefix := scope.Service + "_"
	if !strings.HasPrefix(session, prefix) || len(session) == len(prefix) {
		return "", nativeError(oxp.LookupScopeMismatch, "invalid native session")
	}
	normalized := strings.TrimPrefix(session, prefix)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(n.api, "/")+"/api/v1/sessions/"+url.PathEscape(normalized)+"/spans?limit=500", nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Cache-Control", "no-cache")
	response, err := (&http.Client{Timeout: time.Second}).Do(request)
	if err != nil {
		return "", &oxp.LookupError{Kind: oxp.LookupUnavailable, Err: err}
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		kind := oxp.LookupPermanent
		if response.StatusCode == 404 {
			kind = oxp.LookupMissing
		} else if response.StatusCode >= 500 || response.StatusCode == 429 {
			kind = oxp.LookupUnavailable
		}
		return "", nativeError(kind, fmt.Sprintf("native Analytics status %d", response.StatusCode))
	}
	type row struct {
		ID      string            `json:"span_id"`
		Parent  string            `json:"parent_span_id"`
		Name    string            `json:"span_name"`
		Session string            `json:"session_id"`
		Service string            `json:"service_name"`
		Attrs   map[string]string `json:"span_attributes"`
	}
	var page struct {
		Spans []row `json:"spans"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&page); err != nil {
		return "", nativeError(oxp.LookupPermanent, "invalid native Analytics response")
	}
	index := make(map[string]row)
	for _, v := range page.Spans {
		if _, exists := index[v.ID]; exists {
			return "", nativeError(oxp.LookupAmbiguous, "duplicate native span ID")
		}
		index[v.ID] = v
	}
	exact := func(id string) (row, error) {
		v, ok := index[id]
		if !ok {
			return row{}, nativeError(oxp.LookupMissing, "exact native ancestry not yet completed")
		}
		if v.Session != normalized || v.Service != scope.Service || v.Attrs["session.id"] != session || v.Attrs["ioa_observe.agent.trace_id"] != r.TraceId {
			return row{}, nativeError(oxp.LookupScopeMismatch, "native span scope mismatch")
		}
		return v, nil
	}
	child, err := exact(r.SpanId)
	if err != nil {
		return "", err
	}
	if child.Name != "a2a.client.send_message" || !validEventID(child.Parent, 16) || child.Parent == child.ID {
		return "", nativeError(oxp.LookupScopeMismatch, "unsupported native A2A ancestry")
	}
	parent, err := exact(child.Parent)
	if err != nil {
		return "", err
	}
	if parent.Name != "a2a_http_send.task" {
		return "", nativeError(oxp.LookupScopeMismatch, "unexpected native send parent")
	}
	// Upstream HttpA2AMessenger.send creates new_text_message(task). Its task
	// input records self, agent_name and that exact task; no sibling selection.
	var input struct {
		Args   []json.RawMessage          `json:"args"`
		Kwargs map[string]json.RawMessage `json:"kwargs"`
	}
	if json.Unmarshal([]byte(parent.Attrs["ioa_observe.entity.input"]), &input) != nil || len(input.Args) != 3 || len(input.Kwargs) != 0 {
		return "", nativeError(oxp.LookupScopeMismatch, "unsupported native send input")
	}
	var tool, text string
	if json.Unmarshal(input.Args[1], &tool) != nil || tool != scope.Tool || json.Unmarshal(input.Args[2], &text) != nil || text == "" {
		return "", nativeError(oxp.LookupScopeMismatch, "native send input identity mismatch")
	}
	return text, nil
}

func (s *cognitionEngineServer) evaluateNative(ctx context.Context, r *cev1.EvaluateRequest) (*cev1.EvaluateResponse, error) {
	started := time.Now()
	policy := s.oxpretry
	if policy.attempts == 0 {
		policy = defaultOXPRetryPolicy()
	}
	var text string
	var err error
	for attempt := 0; attempt < policy.attempts; attempt++ {
		text, err = s.native.lookup(ctx, r)
		if err == nil || ctx.Err() != nil || (oxp.ErrorKind(err) != oxp.LookupMissing && oxp.ErrorKind(err) != oxp.LookupUnavailable) || attempt == policy.attempts-1 {
			break
		}
		timer := time.NewTimer(policy.interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			err = ctx.Err()
		case <-timer.C:
		}
		if ctx.Err() != nil {
			break
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	result := &cev1.EvaluateResponse{TraceId: r.TraceId, ContextSufficiency: cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_DEGRADED_ATOMIC}
	if err != nil {
		log.Printf("flow component=fake-ce event=native_content trace_id=%s span_id=%s content_evaluated=false outcome=DENY elapsed_ms=%d error=%q", r.TraceId, r.SpanId, time.Since(started).Milliseconds(), err)
		if errors.Is(err, context.Canceled) {
			return nil, status.Error(codes.Canceled, "native lookup canceled")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, status.Error(codes.DeadlineExceeded, "native lookup deadline exceeded")
		}
		if oxp.ErrorKind(err) != oxp.LookupMissing {
			return nil, status.Error(codes.FailedPrecondition, "native evidence unavailable, invalid or ambiguous")
		}
		result.Outcome = cev1.Decision_DECISION_DENY
		result.DenialReason = cev1.DenialReason_DENIAL_REASON_MISSING_CONTEXT
		result.Reason = "exact native content binding unavailable before retry limit"
		result.ChecksRun = []*cev1.CheckResult{{CheckId: "NATIVE_OXP_CONTENT", Passed: false, Reason: result.Reason}}
		return result, nil
	}
	result.Outcome = cev1.Decision_DECISION_ALLOW
	ruleID, ruleReason, blocked := s.policy.matchingRule(r.DestinationAgentId, text)
	if blocked {
		result.Outcome = cev1.Decision_DECISION_DENY
		result.DenialReason = cev1.DenialReason_DENIAL_REASON_DEVIATES_FROM_INTENT
	}
	result.Reason = "synthetic policy evaluated exact native send task input"
	result.ChecksRun = []*cev1.CheckResult{{CheckId: "NATIVE_OXP_CONTENT", Passed: true, Reason: "exact native session and send-parent binding"}, {CheckId: "DEMO_CONTENT_POLICY", Passed: result.Outcome == cev1.Decision_DECISION_ALLOW, Reason: result.Reason}}
	if blocked {
		result.Reason = ruleReason
		result.ChecksRun = append(result.ChecksRun, &cev1.CheckResult{CheckId: ruleID, Passed: false, Reason: ruleReason})
	}
	log.Printf("flow component=fake-ce event=native_content trace_id=%s span_id=%s content_evaluated=true outcome=%s rule_id=%q reason=%q elapsed_ms=%d", r.TraceId, r.SpanId, result.Outcome, ruleID, result.Reason, time.Since(started).Milliseconds())
	return result, nil
}
