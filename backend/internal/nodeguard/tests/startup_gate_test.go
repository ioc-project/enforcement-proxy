// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard_test

import (
	nodeguard "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"strings"
	"testing"
)

func TestTransparentExitStartsClosedUntilProxyInstanceQualification(t *testing.T) {
	rules, err := (nodeguard.Policy{Mode: "envoy"}).Rules(false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rules, "-A IOC_GUARD_READY -j DROP") || strings.Contains(rules, "--dport 15001 -j ACCEPT") {
		t.Fatal("application can reach a proxy before its active filters are qualified")
	}
}
