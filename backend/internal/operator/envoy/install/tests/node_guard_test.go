// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package install_test

import (
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	"testing"
)

func TestNativeTemplateCannotStartWithoutNodeGuardRelease(t *testing.T) {
	_, _, dep := optest.Fixture(t)
	old := common.Release{}
	if err := install.PatchTemplate(dep, "binding", "hash", "profile", old, nil); err == nil {
		t.Fatal("native application can start without node containment barrier")
	}
}
