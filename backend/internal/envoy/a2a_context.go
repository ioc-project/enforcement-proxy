// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import (
	"encoding/json"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
)

type observeActivity protocolcontext.Reference

func (a observeActivity) extra() map[string]string { return protocolcontext.Reference(a).Extra() }

func a2aActivity(body []byte, truncated bool) (observeActivity, error) {
	a, err := protocolcontext.A2A(body, truncated)
	return observeActivity(a), err
}

func mcpActivity(body []byte, truncated bool, trace, span string) (observeActivity, error) {
	a, err := protocolcontext.MCP(body, truncated, trace, span)
	return observeActivity(a), err
}

func a2aPath(body json.RawMessage, path []string) (json.RawMessage, bool, error) {
	return protocolcontext.JSONPath(body, path)
}

func pathWith(path []string, key string) []string {
	return append(path[:len(path):len(path)], key)
}

var a2aActivityShapes = func() []struct{ carrier []string } {
	var shapes []struct{ carrier []string }
	for _, carrier := range protocolcontext.A2ACarriers() {
		shapes = append(shapes, struct{ carrier []string }{carrier})
	}
	return shapes
}()
