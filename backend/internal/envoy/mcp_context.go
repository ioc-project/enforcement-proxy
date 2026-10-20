package envoy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// Native MCP requests carry their context in params._meta. Control traffic
// without metadata can use an existing HTTP context, but never a fabricated one.
// The JSON-RPC id and _meta.fork_id are optional provenance for CF.
func mcpActivity(body []byte, truncated bool, httpTrace, httpSpan string) (observeActivity, error) {
	if truncated {
		return observeActivity{}, fmt.Errorf("truncated MCP context")
	}
	if len(body) == 0 {
		return observeActivity{TraceID: httpTrace, SpanID: httpSpan}, nil
	}
	if !json.Valid(body) {
		return observeActivity{}, fmt.Errorf("invalid MCP context JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := uniqueJSONValue(decoder); err != nil {
		return observeActivity{}, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return observeActivity{}, fmt.Errorf("multiple MCP JSON values")
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(body, &object) != nil || object == nil {
		return observeActivity{}, fmt.Errorf("invalid MCP request object")
	}
	var method string
	if json.Unmarshal(object["method"], &method) != nil || method == "" {
		return observeActivity{}, fmt.Errorf("missing MCP method")
	}
	messageID, err := mcpMessageID(object["id"])
	if err != nil {
		return observeActivity{}, err
	}
	fallback := func() (observeActivity, error) {
		if method == "tools/call" {
			return observeActivity{}, fmt.Errorf("missing native MCP tool context")
		}
		return observeActivity{TraceID: httpTrace, SpanID: httpSpan, MessageID: messageID}, nil
	}
	paramsRaw, present := object["params"]
	if !present || bytes.Equal(paramsRaw, []byte("null")) {
		return fallback()
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(paramsRaw, &params) != nil || params == nil {
		return observeActivity{}, fmt.Errorf("invalid MCP params")
	}
	metaRaw, present := params["_meta"]
	if !present {
		return fallback()
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(metaRaw, &meta) != nil || meta == nil {
		return observeActivity{}, fmt.Errorf("invalid MCP metadata")
	}
	carrierRaw, present := meta["traceparent"]
	if !present {
		return fallback()
	}
	var carrier string
	if json.Unmarshal(carrierRaw, &carrier) != nil {
		return observeActivity{}, fmt.Errorf("invalid MCP traceparent type")
	}
	trace, valid := validTraceparent(carrier)
	if !valid || len(carrier) != 55 || !strings.HasPrefix(carrier, "00-") || carrier != strings.ToLower(carrier) {
		return observeActivity{}, fmt.Errorf("invalid MCP traceparent")
	}
	var forkID string
	if raw, present := meta["fork_id"]; present && !bytes.Equal(raw, []byte("null")) {
		if json.Unmarshal(raw, &forkID) != nil || (forkID != "" && !cf.ValidCorrelationID(forkID)) {
			return observeActivity{}, fmt.Errorf("invalid MCP fork ID")
		}
	}
	// The SDK writes the session ID flat into _meta under the dotted OTel key.
	var sessionID string
	if raw, present := meta["session.id"]; present && !bytes.Equal(raw, []byte("null")) {
		if json.Unmarshal(raw, &sessionID) != nil || (sessionID != "" && !cf.ValidCorrelationID(sessionID)) {
			return observeActivity{}, fmt.Errorf("invalid MCP session ID")
		}
	}
	// The SDK writes the event ID flat into _meta under the dotted key, like the session ID. It is the
	// *.message.sent event of the send; the pre-call event ID is read next.
	var eventID string
	if raw, present := meta["event.id"]; present && !bytes.Equal(raw, []byte("null")) {
		if json.Unmarshal(raw, &eventID) != nil || (eventID != "" && !cf.ValidCorrelationID(eventID)) {
			return observeActivity{}, fmt.Errorf("invalid MCP event ID")
		}
	}
	// The pre-call event that holds the tool arguments, under its own flat dotted key.
	var preCallEventID string
	if raw, present := meta["precall.event.id"]; present && !bytes.Equal(raw, []byte("null")) {
		if json.Unmarshal(raw, &preCallEventID) != nil || (preCallEventID != "" && !cf.ValidCorrelationID(preCallEventID)) {
			return observeActivity{}, fmt.Errorf("invalid MCP pre-call event ID")
		}
	}
	return observeActivity{TraceID: trace, SpanID: strings.Split(carrier, "-")[2], MessageID: messageID, ForkID: forkID, SessionID: sessionID, EventID: eventID, PreCallEventID: preCallEventID}, nil
}

// mcpMessageID reads the JSON-RPC id, which is a string or a number. Absent and
// null (notifications) mean unavailable.
func mcpMessageID(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}
	var id string
	if json.Unmarshal(raw, &id) != nil {
		var number json.Number
		if json.Unmarshal(raw, &number) != nil {
			return "", fmt.Errorf("invalid MCP request id")
		}
		id = number.String()
	}
	if id != "" && !cf.ValidCorrelationID(id) {
		return "", fmt.Errorf("invalid MCP request id")
	}
	return id, nil
}
