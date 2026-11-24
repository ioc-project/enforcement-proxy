// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime_test

import (
	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	"testing"
)

func TestSHADiCannotClaimContainmentWithoutStartupBarrier(t *testing.T) {
	_, ids, plan, _, deps, images := optest.SHADiFixture(t)
	delete(images, "IOC_NODE_GUARD_IMAGE")
	delete(images, "IOC_NODE_GUARD_PUBLIC_KEY")
	var member reconciler.WorkloadIdentity
	for _, id := range ids.Workloads {
		if id.Kind == reconciler.AgentResource {
			member = id
		}
	}
	if _, err := shadiruntime.Template(deps["agent"], member, ids.MASID, "binding", plan, images); err == nil {
		t.Fatal("SHADi application can start without node containment")
	}
}
