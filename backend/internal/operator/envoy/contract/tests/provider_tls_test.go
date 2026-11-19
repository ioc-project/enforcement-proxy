// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package contract_test

import (
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	"testing"
)

func TestProviderTLSRequiresMatchingInspectedTransport(t *testing.T) {
	settings := map[string]string{"AI_GATEWAY_BASE_URL": "http://model.example/v1"}
	got, err := contract.ParseProviderTLS(`{"AI_GATEWAY_BASE_URL":"https://model.example:8443/v1"}`, settings)
	if err != nil || len(got) != 1 || got[0].Host != "model.example" || got[0].Port != 8443 {
		t.Fatalf("got %v: %v", got, err)
	}
	for _, raw := range []string{`null`, `{}`, `{"SECRET":"https://model.example/v1"}`, `{"AI_GATEWAY_BASE_URL":"http://model.example/v1"}`, `{"AI_GATEWAY_BASE_URL":"https://other.example/v1"}`, `{"AI_GATEWAY_BASE_URL":"https://user:secret@model.example/v1"}`, `{"AI_GATEWAY_BASE_URL":"https://model.example/v2"}`, `{"AI_GATEWAY_BASE_URL":"https://model.example/v1?"}`, `{"AI_GATEWAY_BASE_URL":"https://127.0.0.1/v1"}`} {
		if _, err := contract.ParseProviderTLS(raw, settings); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	settings["AI_GATEWAY_BASE_URL"] = "https://model.example/v1"
	if _, err := contract.ParseProviderTLS(`{"AI_GATEWAY_BASE_URL":"https://model.example/v1"}`, settings); err == nil {
		t.Fatal("opaque HTTPS accepted as inspected")
	}
}
