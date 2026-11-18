// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package testutil

import (
	"crypto/ed25519"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	corev1 "k8s.io/api/core/v1"
	"maps"
	"testing"
)

// SignGuardReceipt models a trusted node in controller source tests. It is not
// dataplane evidence; live kernel qualification uses a separate isolated fixture.
func SignGuardReceipt(t *testing.T, pod *corev1.Pod) {
	t.Helper()
	if pod.Annotations["ioc.cisco.com/node-guard"] != "shadi-ipc" && len(pod.Spec.Containers) > 2 {
		for i, c := range pod.Spec.Containers {
			if c.Name == "istio-proxy" && i != 1 {
				pod.Spec.Containers[1], pod.Spec.Containers[i] = pod.Spec.Containers[i], pod.Spec.Containers[1]
				break
			}
		}
	}
	if pod.Spec.NodeName == "" {
		pod.Spec.NodeName = "fixture-node"
	}
	pod.Annotations = maps.Clone(pod.Annotations)
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	mode := pod.Annotations[nodeguard.ModeAnnotation]
	if mode == "" {
		mode = "envoy"
		pod.Annotations[nodeguard.ModeAnnotation] = mode
	}
	receipt := nodeguard.Receipt{GuardSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Version: 1, PodUID: string(pod.UID), Namespace: pod.Namespace, Node: pod.Spec.NodeName, Generation: pod.Annotations[nodeguard.GenerationAnnotation], NetNS: 42, Policy: nodeguard.Policy{Mode: mode}}
	token, err := nodeguard.Sign(receipt, ed25519.NewKeyFromSeed(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	pod.Annotations[nodeguard.ReceiptAnnotation] = token
}
