package main

import (
	"context"
	"encoding/json"
	"time"

	cev1 "github.com/cisco-eti/ioc-scale-cfn-svc/pkg/api/ce/v1"
)

// llm_input evidence: the application publishes the model request as an Observe llm.started event
// before it sends it, and the event exporter pushes that event to the CE inbox (events.go). The proxy
// submits the span of the same HTTP request, and the event's llm.call.id and correlation.span_id are
// that span, so the CE finds the request by the exact trace/span pair it was given. No topology
// lookup, no matching by name.
//
// Limits: the text is published from inside the application's own process, like the session reference,
// so a compromised agent could publish a different one. An SDK that emits llm.started only after the
// response leaves the CE without an event at decision time, which is missing context. The input is accepted in two shapes: the raw request (an object with messages) and the
// Observe SDK's GenAI messages (a list of {role, parts}). The model's response is not judged here: it only
// exists after the call, and reaches the CE as part of the next request.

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
	roleToolInput      = "tool_input"      // the arguments of an MCP tool call (mcp_tool_input evidence)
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
		// The Observe SDK publishes the input as GenAI messages, a list of {role, parts}.
		if texts, ok := genAIMessageTexts(event.Data.Input); ok {
			return event.Session.ID, texts, true
		}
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

// genAIMessageTexts reads the input in the Observe SDK's GenAI shape: a list of messages with a role and
// parts. A text part is judged under the message's role, the arguments of a tool_call part under
// tool_call and the response of a tool_call_response part under tool.
func genAIMessageTexts(raw json.RawMessage) ([]llmText, bool) {
	var messages []struct {
		Role  string           `json:"role"`
		Parts []map[string]any `json:"parts"`
	}
	if json.Unmarshal(raw, &messages) != nil || len(messages) == 0 {
		return nil, false
	}
	var texts []llmText
	for _, m := range messages {
		for _, part := range m.Parts {
			role, value := m.Role, part["content"]
			switch part["type"] {
			case "tool_call":
				role, value = roleToolCall, part["arguments"]
			case "tool_call_response":
				role, value = roleTool, part["response"]
			}
			collectStrings(value, func(text string) { texts = append(texts, llmText{role, text}) })
		}
	}
	return texts, true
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
	if r.evidence() == evidenceMCPToolInput || r.evidence() == evidenceA2AMessageInput {
		return role == roleToolInput
	}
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
	return s.evaluateFromInbox(ctx, r, out, rules, started, evidenceLLMInput, preCallLLMTexts)
}
