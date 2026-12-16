// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"
)

func TestCooperativeModeIsExplicitAndInstallerOnly(t *testing.T) {
	const mount = "/etc/sidecar/plugins/ioc-proxy-entrypoint"
	args := []string{"cooperative"}
	if !cooperativeMode(mount, args) || cooperativeMode(mount, nil) || cooperativeMode(mount, []string{"proxy", "sidecar"}) || cooperativeMode("/usr/local/bin/ioc-proxy-entrypoint", args) {
		t.Fatal("cooperative dispatch must not affect native proxy supervision")
	}
}
