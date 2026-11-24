// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/telemetry"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	corev1 "k8s.io/api/core/v1"
)

func TestTelemetryTemplateConfinesAndRetiresRelay(t *testing.T) {
	_, ids, plan, _, deps, images := optest.SHADiFixture(t)
	var member reconciler.WorkloadIdentity
	for _, id := range ids.Workloads {
		if id.Kind == reconciler.AgentResource {
			member = id
		}
	}
	deployment := deps["agent"]
	deployment.Spec.Template.Spec.Containers[0].Env = append(deployment.Spec.Template.Spec.Containers[0].Env,
		corev1.EnvVar{Name: "OTLP_HTTP_ENDPOINT", Value: telemetry.Collector})
	plan.SHADi.Telemetry = map[string]bool{"agent": true}
	next, err := shadiruntime.Template(deployment, member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	var appMount, relayMount *corev1.VolumeMount
	var relay *corev1.Container
	for i := range next.Spec.Template.Spec.Containers {
		container := &next.Spec.Template.Spec.Containers[i]
		for j := range container.VolumeMounts {
			mount := &container.VolumeMounts[j]
			if mount.MountPath != "/run/shadi-telemetry" {
				continue
			}
			if len(container.Command) == 2 && container.Command[1] == "--telemetry" {
				relay = container
				relayMount = mount
			} else {
				appMount = mount
			}
		}
	}
	if relay == nil || relayMount == nil || relayMount.ReadOnly || relay.Image != images["SHADI_VERIFIER_IMAGE"] || *relay.SecurityContext.RunAsUser != 65532 || len(relay.Ports) != 0 || len(relay.VolumeMounts) != 1 {
		t.Fatal("relay was not made a confined, credential-free Unix endpoint")
	}
	if appMount == nil || !appMount.ReadOnly || appMount.Name != relayMount.Name {
		t.Fatal("application was not restricted to a read-only mount of the relay socket")
	}
	pod := corev1.Pod{ObjectMeta: next.Spec.Template.ObjectMeta, Spec: *next.Spec.Template.Spec.DeepCopy()}
	pod.UID = "pod"
	pod.Spec.NodeName = "node"
	transports := []string{images["SHADI_HOST_IMAGE"], images["SHADI_MCP_HOST_IMAGE"], images["SHADI_VERIFIER_IMAGE"]}
	if _, err := nodeguard.PodPolicy(pod, nil, transports, nil, images["IOC_NODE_GUARD_IMAGE"]); err != nil {
		t.Fatal(err)
	}
	plan.SHADi.Telemetry = nil
	retired, err := shadiruntime.Template(next, member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	for _, container := range retired.Spec.Template.Spec.Containers {
		if container.Name == relay.Name {
			t.Fatal("relay survived removal from the plan")
		}
		for _, env := range container.Env {
			if env.Name == "IOC_SHADI_TELEMETRY_SOCKET" {
				t.Fatal("application retained the retired socket setting")
			}
		}
		for _, mount := range container.VolumeMounts {
			if mount.Name == relayMount.Name {
				t.Fatal("application retained the retired socket mount")
			}
		}
	}
}
