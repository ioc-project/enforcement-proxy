// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime_test

import (
	"encoding/json"
	guardruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard/runtime"
	"testing"
)

func TestCNIConfigurationKeepsReservedDNSObject(t *testing.T) {
	var got guardruntime.CNIConfig
	if err := json.Unmarshal([]byte(`{"dns":{"nameservers":["10.96.0.10"]},"dnsIPs":["10.96.0.10"]}`), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.DNS) != 1 || got.DNS[0] != "10.96.0.10" {
		t.Fatalf("guard DNS inputs lost: %#v", got.DNS)
	}
}
