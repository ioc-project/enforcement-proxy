// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"path/filepath"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material/publication"
)

func TestMaterializeRejectsUnboundedOutputRootBeforeIO(t *testing.T) {
	plan, opts := materializeFixture(t)
	for _, path := range []string{"/", filepath.Join(opts.OutputDirectory, "child") + "/.."} {
		opts.OutputDirectory = path
		if err := publication.ValidatePlan(plan, opts); err == nil {
			t.Fatal("unbounded output root accepted")
		}
	}
}
