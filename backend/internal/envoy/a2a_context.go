package envoy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// a2aReference supports the NOA SDK's REST SendMessageRequest wire shape only.
// It selects an activity reference without modifying the body or HTTP carrier.
func a2aReference(body []byte, truncated bool) (string, string, error) {
	if truncated {
		return "", "", fmt.Errorf("truncated A2A context")
	}
	if !json.Valid(body) {
		return "", "", fmt.Errorf("invalid A2A context JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := uniqueJSONValue(decoder); err != nil {
		return "", "", err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return "", "", fmt.Errorf("multiple A2A JSON values")
	}
	current := json.RawMessage(body)
	for _, key := range []string{"message", "metadata", "observe", "traceparent"} {
		var object map[string]json.RawMessage
		if json.Unmarshal(current, &object) != nil || object == nil {
			return "", "", fmt.Errorf("invalid A2A Observe context path")
		}
		var present bool
		current, present = object[key]
		if !present {
			return "", "", fmt.Errorf("missing A2A Observe context")
		}
	}
	var parent string
	if json.Unmarshal(current, &parent) != nil {
		return "", "", fmt.Errorf("invalid A2A Observe traceparent type")
	}
	if len(parent) != 55 || !strings.HasPrefix(parent, "00-") {
		return "", "", fmt.Errorf("missing or invalid A2A Observe traceparent")
	}
	// The pinned OTel propagator rejects Level 2 flags 03. Validate the W3C
	// version-00 wire format here; flags are bits, never authorization decisions.
	traceID, valid := validTraceparent(parent)
	if !valid || parent != strings.ToLower(parent) {
		return "", "", fmt.Errorf("invalid A2A Observe traceparent")
	}
	return traceID, strings.Split(parent, "-")[2], nil
}

// Reject duplicate keys instead of letting different JSON readers select different
// activities from the same payload. json.Unmarshal above checks JSON syntax.
func uniqueJSONValue(d *json.Decoder) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			s, ok := key.(string)
			if !ok || seen[s] {
				return fmt.Errorf("ambiguous A2A JSON object")
			}
			seen[s] = true
			if err := uniqueJSONValue(d); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := uniqueJSONValue(d); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("invalid A2A JSON delimiter")
	}
	_, err = d.Token()
	return err
}
