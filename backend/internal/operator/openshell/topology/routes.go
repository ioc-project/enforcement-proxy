// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func openShellHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.ForceQuery || strings.ContainsAny(u.Host, "*\\ ") {
		return nil, errors.New("OpenShell requires exact HTTP URL without credentials, query or fragment")
	}
	if u.Port() != "" {
		n, err := strconv.Atoi(u.Port())
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("OpenShell invalid HTTP port")
		}
	}
	return u, nil
}

func compileOpenShellKubeRoutes(plan *Plan, namespace, binding string, owners map[string]string, ids reconciler.IdentityConfig) error {
	external := map[string]string{}
	for _, e := range ids.ExternalDestinations {
		external[e.Setting] = e.AgentID
	}
	portOf := func(u *url.URL) int {
		if u.Port() != "" {
			n, _ := strconv.Atoi(u.Port())
			return n
		}
		if u.Scheme == "https" {
			return 443
		}
		return 80
	}
	local := func(raw string, kind reconciler.ResourceKind) (*url.URL, string, error) {
		u, err := openShellHTTPURL(raw)
		if err != nil {
			return nil, "", err
		}
		if u.Scheme != "http" {
			return nil, "", errors.New("OpenShell native Service routes require inspected HTTP")
		}
		host := strings.TrimSuffix(u.Hostname(), ".")
		for _, suffix := range []string{"." + namespace + ".svc.cluster.local", "." + namespace + ".svc", "." + namespace} {
			if strings.HasSuffix(host, suffix) {
				host = strings.TrimSuffix(host, suffix)
				break
			}
		}
		w, ok := plan.Workloads[owners[host]]
		if !ok || w.Identity.Kind != kind {
			return nil, "", errors.New("OpenShell target has no declared compatible native Service owner")
		}
		tunnel, ok := plan.Tunnels[host+":"+strconv.Itoa(portOf(u))]
		if !ok {
			return nil, "", errors.New("OpenShell URL port absent from Service")
		}
		u.Host = net.JoinHostPort(binding+"-client."+namespace+".svc.cluster.local", strconv.Itoa(tunnel.LocalPort))
		dest := w.Identity.AgentID
		if kind == reconciler.MCPResource {
			dest = w.Identity.MCPServerID
		}
		return u, dest, nil
	}
	for name, w := range plan.Workloads {
		add := func(u *url.URL, dest, protocol string, methods []string, control bool) {
			path := u.EscapedPath()
			if path == "" {
				path = "/"
			}
			route := openshellmiddleware.Route{Scheme: u.Scheme, Host: strings.ToLower(u.Hostname()), Port: uint32(portOf(u)), Method: "POST", Path: path, DestinationAgentID: dest, Protocol: protocol, ItemKind: "l9_message", ActivityContext: "http", JSONRPCMethods: methods, Control: control}
			if protocol == "mcp" {
				route.ItemKind = "tool_call"
				route.ActivityContext = "mcp_observe"
			}
			if protocol == "a2a" {
				route.ActivityContext = "a2a_observe"
			}
			w.Routes = append(w.Routes, route)
		}
		if raw := w.Environment["A2A_HTTP_URLS"]; raw != "" {
			urls, err := openShellURLMap(raw)
			if err != nil {
				return err
			}
			seen := map[string]bool{}
			aliases := []string{}
			for alias := range urls {
				aliases = append(aliases, alias)
			}
			sort.Strings(aliases)
			for _, alias := range aliases {
				u, dest, err := local(urls[alias], reconciler.AgentResource)
				if err != nil {
					return err
				}
				urls[alias] = u.String()
				if seen[u.String()] {
					continue
				}
				seen[u.String()] = true
				for _, operation := range []string{"message:send", "message:stream"} {
					route := *u
					escaped := strings.TrimRight(u.EscapedPath(), "/") + "/" + operation
					route.Path = strings.TrimRight(route.Path, "/") + "/" + operation
					route.RawPath = escaped
					add(&route, dest, "a2a", nil, false)
				}
			}
			raw, _ := json.Marshal(urls)
			w.Environment["A2A_HTTP_URLS"] = string(raw)
		}
		if control := w.Environment["MCP_CONTROL_URL"]; control != "" && control != w.Environment["MCP_SERVER_URL"] {
			return errors.New("OpenShell MCP controls require same inspected endpoint")
		}
		if raw := w.Environment["MCP_SERVER_URL"]; raw != "" {
			u, dest, err := local(raw, reconciler.MCPResource)
			if err != nil {
				return err
			}
			w.Environment["MCP_SERVER_URL"], w.Environment["MCP_CONTROL_URL"] = u.String(), u.String()
			add(u, dest, "mcp", []string{"tools/call"}, false)
			add(u, dest, "mcp", []string{"server/discover", "initialize", "notifications/initialized", "tools/list", "ping"}, true)
			for _, method := range []string{"GET", "DELETE"} {
				add(u, dest, "mcp", nil, true)
				w.Routes[len(w.Routes)-1].Method = method
			}
		}
		for _, setting := range []string{"AI_GATEWAY_BASE_URL", "OPENAI_BASE_URL"} {
			if raw := w.Environment[setting]; raw != "" {
				if external[setting] == "" {
					return errors.New("OpenShell provider lacks canonical external identity")
				}
				u, err := openShellHTTPURL(raw)
				if err != nil {
					return err
				}
				escaped := strings.TrimRight(u.EscapedPath(), "/") + "/chat/completions"
				u.Path = strings.TrimRight(u.Path, "/") + "/chat/completions"
				u.RawPath = escaped
				add(u, external[setting], "llm", nil, false)
			}
		}
		if err := openShellTelemetry(&w); err != nil {
			return err
		}
		// Validate generated business/control routes against the actual middleware
		// contract, including duplicate/conflicting endpoints and canonical IDs.
		config := openshellmiddleware.Config{GatewayID: binding, Audience: binding, PublicKeyFile: "/public.pem", Activation: &runtimegate.Reference{}, Sandboxes: []openshellmiddleware.Sandbox{{ID: "validation-only", MASID: plan.MASID, AgentID: func() string {
			if w.Identity.Kind == reconciler.MCPResource {
				return w.Identity.MCPServerID
			}
			return w.Identity.AgentID
		}(), Routes: w.Routes}}}
		// Activation is supplied only by runtime provisioning; route validation needs
		// the same structural validator without inventing an active binding.
		if err := config.Validate(); err != nil {
			return err
		}
		plan.Workloads[name] = w
	}
	return nil
}

func openShellURLMap(raw string) (map[string]string, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("OpenShell A2A requires URL map")
	}
	out := map[string]string{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, errors.New("OpenShell invalid A2A URL map")
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("OpenShell invalid A2A alias")
		}
		if _, ok := out[key]; ok {
			return nil, errors.New("OpenShell duplicate A2A alias")
		}
		var value string
		if decoder.Decode(&value) != nil {
			return nil, errors.New("OpenShell A2A URL must be string")
		}
		out[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, errors.New("OpenShell invalid A2A map")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, errors.New("OpenShell trailing A2A input")
	}
	return out, nil
}

func openShellTelemetry(w *Workload) error {
	for _, signal := range []string{"TRACES", "LOGS", "METRICS"} {
		if raw := w.Environment["OTEL_EXPORTER_OTLP_"+signal+"_ENDPOINT"]; raw != "" {
			return errors.New("OpenShell signal-specific OTel endpoints unsupported")
		}
		if protocol := w.Environment["OTEL_EXPORTER_OTLP_"+signal+"_PROTOCOL"]; protocol != "" && protocol != "http/protobuf" && protocol != "http/json" {
			return errors.New("OpenShell OTel signals require HTTP export protocol")
		}
	}
	for _, setting := range []string{"OTLP_HTTP_ENDPOINT", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		raw := w.Environment[setting]
		if raw == "" {
			continue
		}
		if setting == "OTEL_EXPORTER_OTLP_ENDPOINT" && w.Environment["OTEL_EXPORTER_OTLP_PROTOCOL"] != "http/protobuf" && w.Environment["OTEL_EXPORTER_OTLP_PROTOCOL"] != "http/json" {
			return errors.New("OpenShell OTel endpoint requires explicit HTTP protocol")
		}
		u, err := openShellHTTPURL(raw)
		if err != nil {
			return err
		}
		for _, route := range w.Routes {
			if strings.EqualFold(route.Host, u.Hostname()) {
				return errors.New("OpenShell telemetry requires a distinct non-business host")
			}
		}
		port := 80
		if u.Scheme == "https" {
			port = 443
		}
		if u.Port() != "" {
			port, _ = strconv.Atoi(u.Port())
		}
		for _, signal := range []string{"traces", "logs", "metrics"} {
			w.Telemetry = append(w.Telemetry, openshellmiddleware.Route{Scheme: u.Scheme, Host: strings.ToLower(u.Hostname()), Port: uint32(port), Method: "POST", Path: strings.TrimRight(u.EscapedPath(), "/") + "/v1/" + signal})
		}
	}
	return nil
}
