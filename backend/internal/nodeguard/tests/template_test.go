// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	nodeguard "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
	"testing"
)

func TestMissingOrModifiedStartupBarrierFailsClosed(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	public := base64.StdEncoding.EncodeToString(pub)
	image := "guard@sha256:" + strings.Repeat("a", 64)
	init, volume, err := nodeguard.Startup(image, public, "envoy")
	if err != nil {
		t.Fatal(err)
	}
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{nodeguard.ModeAnnotation: "envoy"}}, Spec: corev1.PodSpec{InitContainers: []corev1.Container{init}, Volumes: []corev1.Volume{volume}}}
	if err := nodeguard.ValidateStartup(pod, image, public, "envoy"); err != nil {
		t.Fatal(err)
	}
	changed := pod.DeepCopy()
	changed.Spec.InitContainers[0].Command = []string{"true"}
	if nodeguard.ValidateStartup(*changed, image, public, "envoy") == nil {
		t.Fatal("startup command bypass accepted")
	}
	if nodeguard.ValidateReceipt(pod, public, "envoy") == nil {
		t.Fatal("missing node receipt accepted")
	}
}

func TestRemovedAndUnknownGuardModesFailClosed(t *testing.T) {
	image := "guard@sha256:" + strings.Repeat("a", 64)
	public := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	for _, mode := range []string{"shadi-ipc", "shadi", "unknown", ""} {
		t.Run(mode, func(t *testing.T) {
			policy := nodeguard.Policy{Mode: mode}
			if err := policy.Validate(); err == nil {
				t.Fatal("unsupported policy accepted")
			}
			for _, ipv6 := range []bool{false, true} {
				if rules, err := policy.Rules(ipv6); err == nil || rules != "" {
					t.Fatal("unsupported policy generated firewall rules")
				}
			}
			if _, _, err := nodeguard.Startup(image, public, mode); err == nil {
				t.Fatal("unsupported startup mode accepted")
			}
			pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: "pod", Annotations: map[string]string{nodeguard.ModeAnnotation: mode, nodeguard.GenerationAnnotation: "generation"}}, Spec: corev1.PodSpec{NodeName: "node", Containers: []corev1.Container{{Name: "app", Image: "app", SecurityContext: secure(10001)}, {Name: "istio-proxy", Image: "qualified-proxy", SecurityContext: secure(1337)}}}}
			if _, err := nodeguard.PodPolicy(pod, nil, []string{"qualified-proxy"}, nil); err == nil {
				t.Fatal("unsupported Pod mode accepted as Envoy")
			}
		})
	}
}
