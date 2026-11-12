// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification_test

import (
	"testing"

	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
)

func TestRuntimeReadinessObservesCFNReceiptWithoutGatingProxy(t *testing.T) {
	loaded := `{"stats":[{"name":"wasm.envoy.wasm.runtime.v8.active","value":1},{"name":"wasm.team.binding-traceparent~istio-translated-wasmplugin.vm_reload","value":0},{"name":"wasmcustom.ioc_traceparent.injected","value":0}`
	for _, reachable := range []string{"0", "1"} {
		ready, cfn := qualification.RuntimeReadiness([]byte(loaded+`,{"name":"ioc.audit_cfn_reachable","value":`+reachable+`}]}`), "binding")
		if !ready || cfn != (reachable == "1") {
			t.Fatalf("proxy=%v cfn=%v for receipt observation %s", ready, cfn, reachable)
		}
	}
}
