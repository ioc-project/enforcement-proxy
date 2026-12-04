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
