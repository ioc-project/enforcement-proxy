// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package contract

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const ProviderTLSAnnotation = "ioc.cisco.com/provider-tls-origination"

// ProviderTLS binds an inspected application endpoint to verified upstream TLS.
type ProviderTLS struct {
	Setting     string `json:"setting"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	OriginalURL string `json:"original_url"`
}

func ParseProviderTLS(raw string, settings map[string]string) ([]ProviderTLS, error) {
	if raw == "" {
		return nil, nil
	}
	var declared map[string]string
	if json.Unmarshal([]byte(raw), &declared) != nil || len(declared) == 0 {
		return nil, fmt.Errorf("provider TLS declaration requires a nonempty setting-to-HTTPS map")
	}
	out := []ProviderTLS{}
	hosts := map[string]bool{}
	for setting, endpoint := range declared {
		if setting != "AI_GATEWAY_BASE_URL" && setting != "OPENAI_BASE_URL" {
			return nil, fmt.Errorf("unsupported provider TLS setting")
		}
		upstream, err := url.Parse(endpoint)
		if err != nil || upstream.Scheme != "https" || upstream.Hostname() == "" || upstream.User != nil || upstream.RawQuery != "" || upstream.Fragment != "" || upstream.ForceQuery || net.ParseIP(upstream.Hostname()) != nil || strings.ContainsAny(upstream.Hostname(), "* ") {
			return nil, fmt.Errorf("provider TLS requires a DNS HTTPS endpoint without credentials, query or fragment")
		}
		app, err := url.Parse(settings[setting])
		if err != nil || app.Scheme != "http" || app.Hostname() != upstream.Hostname() || app.User != nil || app.RawQuery != "" || app.ForceQuery || app.Fragment != "" || (app.Port() != "" && app.Port() != "80") || app.EscapedPath() != upstream.EscapedPath() {
			return nil, fmt.Errorf("provider TLS requires matching inspected HTTP port 80 host and path")
		}
		port := 443
		if upstream.Port() != "" {
			port, err = strconv.Atoi(upstream.Port())
			if err != nil || port < 1 || port > 65535 {
				return nil, fmt.Errorf("invalid provider TLS port")
			}
		}
		if hosts[upstream.Hostname()] {
			return nil, fmt.Errorf("provider TLS declarations require unique hosts")
		}
		hosts[upstream.Hostname()] = true
		out = append(out, ProviderTLS{Setting: setting, Host: upstream.Hostname(), Port: port, OriginalURL: endpoint})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Setting < out[j].Setting })
	return out, nil
}
