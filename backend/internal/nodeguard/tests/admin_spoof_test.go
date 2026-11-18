// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard_test

import (
	nodeguard "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"strings"
	"testing"
)

func TestUntrustedReservedPortRepliesCannotSpoofProxyAdministration(t *testing.T) {
	rules, err := (nodeguard.Policy{Mode: "envoy"}).Rules(false)
	if err != nil {
		t.Fatal(err)
	}
	reserved := strings.Index(rules, "-A IOC_GUARD_OUT -p tcp -m tcp --sport 15000:15090 -j DROP")
	reply := strings.Index(rules, "--ctdir REPLY")
	if reserved < 0 || reserved > reply {
		t.Fatal("application reply exception permits counterfeit proxy administration")
	}
}
