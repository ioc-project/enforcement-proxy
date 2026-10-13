package envoy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Native MCP requests carry their context in params._meta. Control traffic
// without metadata can use an existing HTTP context, but never a fabricated one.
func mcpReference(body []byte, truncated bool, httpTrace, httpSpan string) (string, string, error) {
	if truncated {
		return "", "", fmt.Errorf("truncated MCP context")
	}
	if len(body) == 0 {
		return httpTrace, httpSpan, nil
	}
	if !json.Valid(body) {
		return "", "", fmt.Errorf("invalid MCP context JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := uniqueJSONValue(decoder); err != nil {
		return "", "", err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return "", "", fmt.Errorf("multiple MCP JSON values")
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(body, &object) != nil || object == nil {
		return "", "", fmt.Errorf("invalid MCP request object")
	}
	var method string
	if json.Unmarshal(object["method"], &method) != nil || method == "" {
		return "", "", fmt.Errorf("missing MCP method")
	}
	fallback := func() (string, string, error) {
		if method == "tools/call" {
			return "", "", fmt.Errorf("missing native MCP tool context")
		}
		return httpTrace, httpSpan, nil
	}
	paramsRaw, present := object["params"]
	if !present || bytes.Equal(paramsRaw, []byte("null")) {
		return fallback()
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(paramsRaw, &params) != nil || params == nil {
		return "", "", fmt.Errorf("invalid MCP params")
	}
	metaRaw, present := params["_meta"]
	if !present {
		return fallback()
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(metaRaw, &meta) != nil || meta == nil {
		return "", "", fmt.Errorf("invalid MCP metadata")
	}
	carrierRaw, present := meta["traceparent"]
	if !present {
		return fallback()
	}
	var carrier string
	if json.Unmarshal(carrierRaw, &carrier) != nil {
		return "", "", fmt.Errorf("invalid MCP traceparent type")
	}
	trace, valid := validTraceparent(carrier)
	if !valid || len(carrier) != 55 || !strings.HasPrefix(carrier, "00-") || carrier != strings.ToLower(carrier) {
		return "", "", fmt.Errorf("invalid MCP traceparent")
	}
	return trace, strings.Split(carrier, "-")[2], nil
}
