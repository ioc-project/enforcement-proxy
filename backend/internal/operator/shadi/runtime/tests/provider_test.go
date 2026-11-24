// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime_test

import (
	"encoding/json"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/provider/configuration"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	corev1 "k8s.io/api/core/v1"
	"testing"
)

func TestProviderTemplatePreservesCredentialCustodyAndNodePolicy(t *testing.T) {
	_, ids, plan, _, deps, images := optest.SHADiFixture(t)
	plan.SHADi.Providers = map[string]configuration.Config{"agent": {MASID: ids.MASID, Source: "canonical-agent"}}
	plan.SHADi.ProviderHosts = map[string]string{"agent": "planner-mcp"}
	var member reconciler.WorkloadIdentity
	for _, id := range ids.Workloads {
		if id.Kind == reconciler.AgentResource {
			member = id
		}
	}
	dep, err := shadiruntime.Template(deps["agent"], member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	ledger := map[string]bool{}
	json.Unmarshal([]byte(dep.Spec.Template.Annotations["ioc.cisco.com/shadi-containers"]), &ledger)
	providers := 0
	for _, c := range dep.Spec.Template.Spec.Containers {
		isProvider := len(c.Command) == 2 && c.Command[1] == "--provider"
		if isProvider {
			providers++
			if !ledger[c.Name] || *c.SecurityContext.RunAsUser != 65532 || len(c.Ports) != 0 {
				t.Fatal("unprotected provider")
			}
		}
		if !ledger[c.Name] {
			found := false
			for _, m := range c.VolumeMounts {
				if m.MountPath == "/credentials" || m.MountPath == "/etc/sidecar/api" {
					t.Fatal("app received credentials")
				}
				if m.MountPath == "/run/provider" {
					found = true
					if !m.ReadOnly {
						t.Fatal("application can replace provider socket")
					}
				}
			}
			if !found {
				t.Fatal("missing provider IPC")
			}
		}
	}
	if providers != 1 {
		t.Fatal("missing provider")
	}
	pod := corev1.Pod{ObjectMeta: dep.Spec.Template.ObjectMeta, Spec: *dep.Spec.Template.Spec.DeepCopy()}
	pod.UID = "pod"
	pod.Spec.NodeName = "node"
	transports := []string{images["SHADI_HOST_IMAGE"], images["SHADI_MCP_HOST_IMAGE"], images["SHADI_VERIFIER_IMAGE"]}
	if _, err := nodeguard.PodPolicy(pod, nil, transports, nil, images["IOC_NODE_GUARD_IMAGE"]); err != nil {
		t.Fatal(err)
	}
	for i := range pod.Spec.Containers {
		if !ledger[pod.Spec.Containers[i].Name] {
			for j := range pod.Spec.Containers[i].VolumeMounts {
				if pod.Spec.Containers[i].VolumeMounts[j].MountPath == "/run/provider" {
					pod.Spec.Containers[i].VolumeMounts[j].ReadOnly = false
				}
			}
		}
	}
	if _, err := nodeguard.PodPolicy(pod, nil, transports, nil, images["IOC_NODE_GUARD_IMAGE"]); err == nil {
		t.Fatal("writable provider IPC passed node qualification")
	}
	if _, err := shadiruntime.Template(dep, member, ids.MASID, "binding", plan, images); err != nil {
		t.Fatalf("reconciliation not idempotent: %v", err)
	}
}
