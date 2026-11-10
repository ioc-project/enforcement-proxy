// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package configuration

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	pb "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/api/openshell/middlewarev1"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
)

func StringPort(port uint32) string { return strconv.FormatUint(uint64(port), 10) }

func (s Sandbox) Match(target *pb.HttpRequestTarget, body []byte) (Route, error) {
	if target == nil || target.Query != "" {
		return Route{}, errors.New("unregistered request target")
	}
	for _, route := range s.Routes {
		if route.Scheme != target.Scheme || route.Host != target.Host || route.Port != target.Port || route.Method != target.Method || route.Path != target.Path {
			continue
		}
		if len(route.JSONRPCMethods) == 0 {
			if route.Control && len(body) != 0 {
				return Route{}, errors.New("MCP stream/session control must not carry a message")
			}
			return route, nil
		}
		object, err := protocolcontext.Object(body)
		if err != nil {
			return Route{}, err
		}
		var method string
		if json.Unmarshal(object["method"], &method) != nil {
			return Route{}, errors.New("invalid JSON-RPC method")
		}
		for _, allowed := range route.JSONRPCMethods {
			if allowed == method {
				return route, nil
			}
		}
	}
	return Route{}, errors.New("unregistered request target")
}

func Header(headers []*pb.HttpHeader, name string) (string, error) {
	value, count := "", 0
	for _, h := range headers {
		if strings.EqualFold(h.GetName(), name) {
			value = h.GetValue()
			count++
		}
	}
	if count > 1 {
		return "", errors.New("duplicate protected metadata")
	}
	return value, nil
}

func Reference(route Route, body []byte, headers []*pb.HttpHeader) (protocolcontext.Reference, error) {
	parent, err := Header(headers, "traceparent")
	if err != nil {
		return protocolcontext.Reference{}, err
	}
	var httpTrace, httpSpan string
	if parent != "" {
		if trace, valid := protocolcontext.ValidTraceparent(parent); valid && parent == strings.ToLower(parent) && strings.HasPrefix(parent, "00-") {
			httpTrace, httpSpan = trace, strings.Split(parent, "-")[2]
		} else {
			return protocolcontext.Reference{}, errors.New("invalid HTTP activity carrier")
		}
	}
	switch route.ActivityContext {
	case "a2a_observe":
		return protocolcontext.A2A(body, false)
	case "mcp_observe":
		return protocolcontext.MCP(body, false, httpTrace, httpSpan)
	case "http":
		if httpTrace == "" {
			return protocolcontext.Reference{}, errors.New("HTTP activity required")
		}
		return protocolcontext.Reference{TraceID: httpTrace, SpanID: httpSpan}, nil
	default:
		return protocolcontext.Reference{}, errors.New("unsupported activity carrier")
	}
}
