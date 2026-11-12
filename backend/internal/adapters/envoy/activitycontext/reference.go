// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activitycontext

import (
	"encoding/json"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
)

type Activity protocolcontext.Reference

func (a Activity) Extra() map[string]string { return protocolcontext.Reference(a).Extra() }

func A2A(body []byte, truncated bool) (Activity, error) {
	a, err := protocolcontext.A2A(body, truncated)
	return Activity(a), err
}

func MCP(body []byte, truncated bool, trace, span string) (Activity, error) {
	a, err := protocolcontext.MCP(body, truncated, trace, span)
	return Activity(a), err
}

func JSONPath(body json.RawMessage, path []string) (json.RawMessage, bool, error) {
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

func HasActivityCarrier(body []byte) bool {
	var value map[string]any
	if json.Unmarshal(body, &value) != nil {
		return false
	}
	lookup := func(root any, keys ...string) bool {
		for _, key := range keys {
			m, ok := root.(map[string]any)
			if !ok {
				return false
			}
			var present bool
			root, present = m[key]
			if !present {
				return false
			}
		}
		return true
	}
	if lookup(value, "metadata", "observe", "traceparent") || lookup(value, "params", "_meta", "traceparent") {
		return true
	}
	for _, shape := range a2aActivityShapes {
		if lookup(value, pathWith(shape.carrier, "traceparent")...) {
			return true
		}
	}
	return false
}
