package agentbridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"unicode/utf8"
)

func validMCPReply(reply mcpEnvelope, method string) bool {
	if reply.Params != nil {
		return false
	}
	var fields map[string]json.RawMessage
	if reply.Error != nil {
		if json.Unmarshal(reply.Error, &fields) != nil || fields == nil || !mcpInteger.Match(fields["code"]) {
			return false
		}
		var message string
		return len(fields["message"]) > 0 && fields["message"][0] == '"' && json.Unmarshal(fields["message"], &message) == nil
	}
	if json.Unmarshal(reply.Result, &fields) != nil || fields == nil || fields["task"] != nil {
		return false
	}
	switch method {
	case "tools/call":
		var content []json.RawMessage
		if json.Unmarshal(fields["content"], &content) != nil || content == nil {
			return false
		}
		if flag, ok := fields["isError"]; ok && string(flag) != "true" && string(flag) != "false" {
			return false
		}
	case "tools/list":
		var tools []json.RawMessage
		if json.Unmarshal(fields["tools"], &tools) != nil || tools == nil {
			return false
		}
		for _, tool := range tools {
			var entry map[string]json.RawMessage
			if json.Unmarshal(tool, &entry) != nil || entry == nil {
				return false
			}
			var name string
			var schema map[string]json.RawMessage
			if json.Unmarshal(entry["name"], &name) != nil || name == "" || json.Unmarshal(entry["inputSchema"], &schema) != nil || schema == nil {
				return false
			}
			if execution, ok := entry["execution"]; ok {
				var info map[string]json.RawMessage
				if json.Unmarshal(execution, &info) != nil || info == nil || string(info["taskSupport"]) == `"required"` {
					return false
				}
			}
		}
	}
	return true
}

func mcpToolCapabilities(caps map[string]json.RawMessage) bool {
	if caps["tools"] == nil {
		return false
	}
	for key, value := range caps {
		if key == "tools" {
			continue
		}
		var experimental map[string]json.RawMessage
		if key != "experimental" || json.Unmarshal(value, &experimental) != nil || experimental == nil || len(experimental) != 0 {
			return false
		}
	}
	return true
}

type mcpEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

var mcpInteger = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

func validMCPID(id json.RawMessage) bool {
	var value string
	return len(id) > 0 && ((id[0] == '"' && json.Unmarshal(id, &value) == nil) || mcpInteger.Match(id))
}
func sameMCPID(a, b json.RawMessage) bool {
	if !validMCPID(a) || !validMCPID(b) {
		return false
	}
	if a[0] == '"' && b[0] == '"' {
		var x, y string
		_ = json.Unmarshal(a, &x)
		_ = json.Unmarshal(b, &y)
		return x == y
	}
	// JSON integer -0 is 0; Python SDKs serialize it back as 0. Keep both
	// original envelopes unchanged, but compare the equivalent numeric value.
	if bytes.Equal(a, []byte("-0")) {
		a = []byte("0")
	}
	if bytes.Equal(b, []byte("-0")) {
		b = []byte("0")
	}
	return bytes.Equal(a, b)
}
func supportedMCPVersion(v string) bool {
	return v == "2025-03-26" || v == "2025-06-18" || v == "2025-11-25"
}
func mcpError(id json.RawMessage, code int, message string) []byte {
	return mcpJSON(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}
func mcpJSON(value any) []byte { b, _ := json.Marshal(value); return b }

// Reject duplicate keys at every level to avoid parser-dependent method/argument
// interpretation while keeping original bytes for the upstream and audit capture.
func decodeMCP(body []byte, target any) error {
	if !utf8.Valid(body) {
		return errors.New("invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if err := uniqueJSON(d, 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	if len(bytes.TrimSpace(body)) == 0 || bytes.TrimSpace(body)[0] != '{' {
		return errors.New("expected object")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return err
	}
	// encoding/json matches struct fields case-insensitively. MCP peers do not:
	// accepting Method alongside method could mediate ping but execute tools/call.
	for key := range fields {
		switch key {
		case "jsonrpc", "id", "method", "params", "result", "error":
		default:
			return errors.New("unknown MCP envelope field")
		}
	}
	return json.Unmarshal(body, target)
}
func uniqueJSON(d *json.Decoder, depth int) error {
	if depth > 128 {
		return errors.New("JSON nesting limit")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	keys := map[string]bool{}
	for d.More() {
		if delim == '{' {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || keys[name] {
				return errors.New("duplicate JSON key")
			}
			keys[name] = true
		}
		if err := uniqueJSON(d, depth+1); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}
