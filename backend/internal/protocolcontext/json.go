// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package protocolcontext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Object rejects duplicate keys and trailing values before selecting any field.
func Object(raw []byte) (map[string]json.RawMessage, error) {
	// The standard decoder enforces its nesting limit before the recursive
	// duplicate-key walk, including for untrusted middleware route selection.
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, fmt.Errorf("expected one JSON object")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if err := uniqueJSONValue(d); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("expected one JSON object")
	}
	return object, nil
}
