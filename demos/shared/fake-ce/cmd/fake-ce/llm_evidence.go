package main

import (
	"context"
	"encoding/json"
	"log"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
)

// llm_input evidence: the application publishes the model request as an Observe llm.started event
// before it sends it, and the event exporter pushes that event to the CE inbox (events.go). The proxy
// submits the span of the same HTTP request, and the event's llm.call.id and correlation.span_id are
// that span, so the CE finds the request by the exact trace/span pair it was given. No topology
// lookup, no matching by name.
//
// Limits: the text is published by the application itself, like the session reference, so a
// compromised agent could publish a different one. The SDK also emits its own llm.started after the
// response, with the input as a list of parts; only the request-shaped event (an object with
// messages) is accepted, and at decision time only that one can exist. The model's response is not
// judged here: it only exists after the call, and reaches the CE as part of the next request.

// Roles a content rule can judge. A rule without "roles" judges defaultLLMRoles, so the application's
// own system prompt and the static tool definitions are only judged when a rule asks for them.
const (
	roleSystem         = "system"
	roleDeveloper      = "developer"
	roleUser           = "user"
	roleAssistant      = "assistant"
	roleTool           = "tool"
	roleToolCall       = "tool_call"       // arguments of a tool call the assistant made
	roleToolDefinition = "tool_definition" // name and description of a tool offered to the model
)

var (
	defaultLLMRoles = []string{roleUser, roleAssistant, roleTool, roleToolCall}
	knownLLMRoles   = map[string]bool{roleSystem: true, roleDeveloper: true, roleUser: true, roleAssistant: true, roleTool: true, roleToolCall: true, roleToolDefinition: true}
)

type llmStartedEvent struct {
	Type    string `json:"type"`
	Session struct {
		ID string `json:"id"`
	} `json:"session"`
	Data struct {
		Input json.RawMessage `json:"input"`
	} `json:"data"`
}

type llmRequest struct {
	Messages []struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		ToolCalls []struct {
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"function"`
	} `json:"tools"`
}

type llmText struct {
	role string
	text string
}

// preCallLLMTexts returns the session and every judgeable text of the model request carried by a
// pre-call llm.started event, tagged with its role. ok is false for any other event or shape.
func preCallLLMTexts(raw json.RawMessage) (session string, texts []llmText, ok bool) {
	var event llmStartedEvent
	if json.Unmarshal(raw, &event) != nil || event.Type != "llm.started" {
		return "", nil, false
	}
	var request llmRequest
	if json.Unmarshal(event.Data.Input, &request) != nil || len(request.Messages) == 0 {
		return "", nil, false
	}
	for _, m := range request.Messages {
		if text := messageText(m.Content); text != "" {
			texts = append(texts, llmText{m.Role, text})
		}
		for _, call := range m.ToolCalls {
			if call.Function.Arguments != "" {
				texts = append(texts, llmText{roleToolCall, call.Function.Arguments})
			}
		}
	}
	for _, tool := range request.Tools {
		if text := (tool.Function.Name + " " + tool.Function.Description); len(text) > 1 {
			texts = append(texts, llmText{roleToolDefinition, text})
		}
	}
	return event.Session.ID, texts, true
}

// messageText reads an OpenAI message content: a string, or a list of parts with a text field.
func messageText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) != nil {
		return ""
	}
	joined := ""
	for _, p := range parts {
		if p.Text != "" {
			if joined != "" {
				joined += "\n"
			}
			joined += p.Text
		}
	}
	return joined
}

// judges reports whether the rule looks at texts of this role.
func (r compiledContentRule) judges(role string) bool {
	roles := r.Roles
	if len(roles) == 0 {
		roles = defaultLLMRoles
	}
	for _, candidate := range roles {
		if candidate == role {
			return true
		}
	}
	return false
}

func (s *sessionEngine) evaluateLLM(ctx context.Context, r *cev1.EvaluateRequest, out *cev1.EvaluateResponse, rules []compiledContentRule, started time.Time) *cev1.EvaluateResponse {
	logOutcome := func(format string, args ...any) {
		log.Printf("flow component=fake-ce event=oxp_event trace_id=%s span_id=%s evidence=llm_input "+format+" elapsed_ms=%d",
			append(append([]any{r.TraceId, r.SpanId}, args...), time.Since(started).Milliseconds())...)
	}
	if s.events == nil {
		logOutcome("available=false cause=gap reason=no_inbox")
		return missingContext(out, cev1.MissingContextCause_MISSING_CONTEXT_CAUSE_GAP, "this CE has no event inbox to read pre-call model requests from")
	}
	asserted := r.SessionId
	if asserted == "" {
		asserted = r.Extra["ioc.observe.session_id"]
	}
	waitCtx, cancel := context.WithTimeout(ctx, s.wait)
	defer cancel()
	for {
		for _, raw := range s.events.lookup(r.TraceId, r.SpanId) {
			session, texts, ok := preCallLLMTexts(raw)
			if !ok {
				continue
			}
			if asserted != "" && session != "" && asserted != session {
				logOutcome("available=false cause=gap reason=session_mismatch")
				return missingContext(out, cev1.MissingContextCause_MISSING_CONTEXT_CAUSE_GAP, "the pre-call event belongs to another session than the one submitted")
			}
			hit := ""
			for _, text := range texts {
				for _, rule := range rules {
					if hit == "" && rule.judges(text.role) && rule.re.MatchString(text.text) {
						hit = rule.ID
					}
				}
			}
			out.ContextSufficiency = cev1.ContextSufficiency_CONTEXT_SUFFICIENCY_COMPLETE
			check := &cev1.CheckResult{CheckId: "DEMO_CONTENT_POLICY", Passed: hit == "", Reason: "model request published before the call, bound by exact trace and span"}
			if hit != "" {
				out.Outcome = cev1.Decision_DECISION_DENY
				out.DenialReason = cev1.DenialReason_DENIAL_REASON_DEVIATES_FROM_INTENT
				out.Reason = "deterministic content rule " + hit
				check.Reason = out.Reason
			}
			out.ChecksRun = append(out.ChecksRun, check)
			// The LLM route carries no session reference, so the session can only be compared when the
			// sender asserted one; the binding to the call itself is the exact span.
			confirmed := "na"
			if asserted != "" {
				confirmed = "true"
			}
			logOutcome("available=true binding=exact_span session_confirmed=%s rule_hit=%q outcome=%s", confirmed, hit, out.Outcome)
			return out
		}
		select {
		case <-waitCtx.Done():
			logOutcome("available=false cause=race")
			return missingContext(out, cev1.MissingContextCause_MISSING_CONTEXT_CAUSE_RACE,
				"no pre-call llm.started event for this trace and span before the wait limit; the application must publish it before sending the request (NOA_PRE_CALL_EVENTS)")
		case <-time.After(25 * time.Millisecond):
		}
	}
}
