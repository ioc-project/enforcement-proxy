// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package configuration_test

import (
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

func TestProviderRejectsAmbiguousTargets(t *testing.T) {
	for _, target := range []string{"https://user:secret@provider/v1", "https://provider/v1?url=evil", "https://provider/v1?", "https://provider/v1#fragment", "file:///secret", "http://provider/%2e%2e/admin", "https://provider"} {
		c := configuration.Config{MASID: "mas", Source: "agent", Activation: &runtimegate.Reference{}, Routes: []configuration.Route{{Path: "/providers/a/chat/completions", URL: target, Destination: "provider"}}}
		if c.Validate() == nil {
			t.Errorf("accepted %q", target)
		}
	}
	if _, err := configuration.Read(strings.NewReader(`{"mas_id":"mas","source":"a","routes":[],"unknown":true}`)); err == nil {
		t.Fatal("unknown config accepted")
	}
}
