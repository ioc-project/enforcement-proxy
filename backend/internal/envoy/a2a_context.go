package envoy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// observeActivity is the protocol activity a request belongs to, as the Observe
// SDK recorded it. Trace and span select the activity; the optional message and
// fork, session and event IDs are provenance only and travel to CF as registered extra keys.
type observeActivity struct {
	TraceID, SpanID, MessageID, ForkID, SessionID, EventID, PreCallEventID string
}

func (a observeActivity) extra() map[string]string {
	extra := map[string]string{}
	if a.MessageID != "" {
		extra[cf.KeyObserveMessageID] = a.MessageID
	}
	if a.ForkID != "" {
		extra[cf.KeyObserveForkID] = a.ForkID
	}
	if a.SessionID != "" {
		extra[cf.KeyObserveSessionID] = a.SessionID
	}
	// The two event IDs are independent and both go out when present: the carrier event.id names the
	// *.message.sent event of the send, PreCallEventID the pre-call event that holds the input.
	if a.EventID != "" {
		extra[cf.KeyObserveEventID] = a.EventID
	}
	if a.PreCallEventID != "" {
		extra[cf.KeyObservePreCallEventID] = a.PreCallEventID
	}
	if len(extra) == 0 {
		return nil
	}
	return extra
}

// a2aActivity supports the Observe SDK's REST SendMessageRequest (message.metadata)
// and legacy JSON-RPC message/send (params.metadata) wire shapes.
// It selects an activity reference without modifying the body or HTTP carrier.
func a2aActivity(body []byte, truncated bool) (observeActivity, error) {
	if truncated {
		return observeActivity{}, fmt.Errorf("truncated A2A context")
	}
	if !json.Valid(body) {
		return observeActivity{}, fmt.Errorf("invalid A2A context JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := uniqueJSONValue(decoder); err != nil {
		return observeActivity{}, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return observeActivity{}, fmt.Errorf("multiple A2A JSON values")
	}
	// The Observe SDK writes the carrier to the first of params, message or the
	// request that has a metadata field, so both wire shapes are accepted. When
	// both carry one they must agree, otherwise the activity is ambiguous.
	var found []observeActivity
	for _, shape := range []struct{ carrier, messageID []string }{
		{[]string{"message", "metadata", "observe"}, []string{"message", "messageId"}},
		{[]string{"params", "metadata", "observe"}, []string{"params", "message", "messageId"}},
	} {
		raw, present, err := a2aPath(json.RawMessage(body), pathWith(shape.carrier, "traceparent"))
		if err != nil {
			return observeActivity{}, err
		}
		if !present {
			continue
		}
		parent, err := a2aTraceparent(raw)
		if err != nil {
			return observeActivity{}, err
		}
		traceID, _ := validTraceparent(parent)
		activity := observeActivity{TraceID: traceID, SpanID: strings.Split(parent, "-")[2]}
		if activity.ForkID, err = a2aOptionalID(body, pathWith(shape.carrier, "fork_id")); err != nil {
			return observeActivity{}, err
		}
		if activity.MessageID, err = a2aOptionalID(body, shape.messageID); err != nil {
			return observeActivity{}, err
		}
		if activity.SessionID, err = a2aOptionalID(body, pathWith(shape.carrier, "session_id")); err != nil {
			return observeActivity{}, err
		}
		// The SDK writes the event ID flat into the carrier under the dotted key, like MCP does. It
		// is the *.message.sent event of the send; the pre-call event ID is read next.
		if activity.EventID, err = a2aOptionalID(body, pathWith(shape.carrier, "event.id")); err != nil {
			return observeActivity{}, err
		}
		// The pre-call event that holds the message text, carried under its own flat dotted key.
		if activity.PreCallEventID, err = a2aOptionalID(body, pathWith(shape.carrier, "precall.event.id")); err != nil {
			return observeActivity{}, err
		}
		found = append(found, activity)
	}
	if len(found) == 0 {
		return observeActivity{}, fmt.Errorf("missing A2A Observe context")
	}
	if len(found) == 2 && found[0] != found[1] {
		return observeActivity{}, fmt.Errorf("ambiguous A2A Observe context")
	}
	return found[0], nil
}

func pathWith(path []string, key string) []string {
	return append(path[:len(path):len(path)], key)
}

// a2aPath walks nested JSON objects. A missing key is not an error; a
// non-object on the way is.
func a2aPath(current json.RawMessage, path []string) (json.RawMessage, bool, error) {
	for _, key := range path {
		var object map[string]json.RawMessage
		if json.Unmarshal(current, &object) != nil || object == nil {
			return nil, false, fmt.Errorf("invalid A2A Observe context path")
		}
		var present bool
		current, present = object[key]
		if !present {
			return nil, false, nil
		}
	}
	return current, true, nil
}

// a2aOptionalID reads an optional correlation string. Absent, null and empty
// mean unavailable; anything else must be a valid registered ID value.
func a2aOptionalID(body []byte, path []string) (string, error) {
	raw, present, err := a2aPath(json.RawMessage(body), path)
	if err != nil || !present || bytes.Equal(raw, []byte("null")) {
		return "", err
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || (value != "" && !cf.ValidCorrelationID(value)) {
		return "", fmt.Errorf("invalid A2A Observe correlation ID")
	}
	return value, nil
}

func a2aTraceparent(raw json.RawMessage) (string, error) {
	var parent string
	if json.Unmarshal(raw, &parent) != nil {
		return "", fmt.Errorf("invalid A2A Observe traceparent type")
	}
	if len(parent) != 55 || !strings.HasPrefix(parent, "00-") {
		return "", fmt.Errorf("missing or invalid A2A Observe traceparent")
	}
	// The pinned OTel propagator rejects Level 2 flags 03. Validate the W3C
	// version-00 wire format here; flags are bits, never authorization decisions.
	if _, valid := validTraceparent(parent); !valid || parent != strings.ToLower(parent) {
		return "", fmt.Errorf("invalid A2A Observe traceparent")
	}
	return parent, nil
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
