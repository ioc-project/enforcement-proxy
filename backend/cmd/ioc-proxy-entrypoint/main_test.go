// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"slices"
	"testing"
)

func TestValidationRunsBeforeAnyInjectedToolsOrRegularHelpers(t *testing.T) {
	input := []string{"istio-iptables", "--run-validation", "--skip-rule-apply"}
	path, args := entrypoint(input)
	if path != "/usr/local/bin/pilot-agent" || !slices.Equal(args, append([]string{path}, input...)) {
		t.Fatal("validation init incorrectly requires proxy runtime mounts", path, args)
	}
}
func TestNormalProxyCannotSkipTheKernelSupervisor(t *testing.T) {
	path, args := entrypoint([]string{"proxy", "sidecar"})
	if path != "/etc/sidecar/guard-tools/ioc-node-guard" || !slices.Equal(args, []string{path, "supervise", "/usr/local/bin/pilot-agent", "proxy", "sidecar"}) {
		t.Fatal("normal proxy bypasses supervisor", path, args)
	}
}
