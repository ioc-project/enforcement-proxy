// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package mediation_test

import (
	mediation "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"reflect"
	"testing"

	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestEnforcementExtra(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   mediation.Metadata
		want map[string]string
	}{
		{
			name: "no transport and no adapter keys yields nil rather than an empty map",
			in:   mediation.Metadata{MASID: "mas"},
			want: nil,
		},
		{
			name: "transport alone",
			in:   mediation.Metadata{Transport: cf.TransportHTTP},
			want: map[string]string{cf.KeyTransport: cf.TransportHTTP},
		},
		{
			name: "adapter keys merge with the transport the core owns",
			in: mediation.Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
				cf.KeySLIMSource:      "acme/prod/triage",
				cf.KeySLIMDestination: "acme/prod/remediation",
			}},
			want: map[string]string{
				cf.KeyTransport:       cf.TransportSLIM,
				cf.KeySLIMSource:      "acme/prod/triage",
				cf.KeySLIMDestination: "acme/prod/remediation",
			},
		},
		{
			name: "an adapter cannot override the transport discriminator",
			in:   mediation.Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{cf.KeyTransport: cf.TransportHTTP}},
			want: map[string]string{cf.KeyTransport: cf.TransportSLIM},
		},
		{
			name: "blank values are omitted rather than sent empty",
			in: mediation.Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
				cf.KeySLIMChannel: "",
				cf.KeySLIMSource:  "acme/prod/triage",
			}},
			want: map[string]string{cf.KeyTransport: cf.TransportSLIM, cf.KeySLIMSource: "acme/prod/triage"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.EnforcementExtra(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestItemKindDerivedFromCanonicalMetadata(t *testing.T) {
	for _, kind := range []string{cf.ItemKindL9Message, cf.ItemKindToolCall} {
		m := mediation.Metadata{Transport: cf.TransportHTTP, ItemKind: kind, Extra: map[string]string{cf.KeyItemKind: "spoofed"}}
		if got := m.EnforcementExtra()[cf.KeyItemKind]; got != kind {
			t.Fatalf("kind=%q got=%q", kind, got)
		}
		if m.Extra[cf.KeyItemKind] != "spoofed" {
			t.Fatal("input metadata mutated")
		}
	}
	// Protocol-specific audit labels remain separate from CF's semantic registry.
	m := mediation.Metadata{Transport: cf.TransportSLIM, ItemKind: "mcp.tool_call", Extra: map[string]string{cf.KeyItemKind: cf.ItemKindToolCall}}
	if got := m.EnforcementExtra()[cf.KeyItemKind]; got != cf.ItemKindToolCall {
		t.Fatalf("protocol label overwrote semantic kind: %q", got)
	}
}

// Whatever the core builds must survive the CF client's registry check, or the
// two halves of ADR 0031 have drifted apart.
func TestEnforcementExtraOnlyEmitsRegisteredKeys(t *testing.T) {
	extra := mediation.Metadata{Transport: cf.TransportSLIM, Extra: map[string]string{
		cf.KeySLIMSource:      "acme/prod/triage",
		cf.KeySLIMDestination: "acme/prod/remediation",
		cf.KeySLIMSessionID:   "session-7",
		cf.KeySLIMChannel:     "acme/prod/incident-42",
		cf.KeyL9EpisodeURN:    "urn:l9:episode:abc",
		cf.KeyItemKind:        cf.ItemKindToolCall,
	}}.EnforcementExtra()
	for key := range extra {
		if !cf.IsRegisteredKey(key) {
			t.Fatalf("core emitted unregistered key %q", key)
		}
	}
}
