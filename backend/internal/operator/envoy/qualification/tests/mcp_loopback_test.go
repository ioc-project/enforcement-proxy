// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification_test

import (
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestMCPLoopbackGuardRejectsRewrittenPrivilegedLoader(t *testing.T) {
	image := "guard@sha256:" + strings.Repeat("a", 64)
	guard := optest.MCPGuard(image)
	if !qualification.ValidMCPGuard(guard, image) {
		t.Fatal("qualified guard rejected")
	}
	for _, mutate := range []func(*corev1.Container){func(c *corev1.Container) { policy := corev1.ContainerRestartPolicyAlways; c.RestartPolicy = &policy }, func(c *corev1.Container) {
		c.Lifecycle = &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: []string{"sh", "-c", "unqualified-hook"}}}}
	}, func(c *corev1.Container) { c.StartupProbe = &corev1.Probe{} }, func(c *corev1.Container) { c.LivenessProbe = &corev1.Probe{} }, func(c *corev1.Container) { c.ReadinessProbe = &corev1.Probe{} }, func(c *corev1.Container) { c.Image = "guard:latest" }, func(c *corev1.Container) { c.Args = []string{"arbitrary"} }, func(c *corev1.Container) {
		c.VolumeMounts = []corev1.VolumeMount{{Name: "credentials", MountPath: "/credentials"}}
	}, func(c *corev1.Container) {
		c.SecurityContext.Capabilities.Add = append(c.SecurityContext.Capabilities.Add, "SYS_ADMIN")
	}} {
		copy := guard.DeepCopy()
		mutate(copy)
		if qualification.ValidMCPGuard(*copy, image) {
			t.Fatal("modified privileged guard accepted")
		}
	}
}

func TestMCPLoopbackProbeRequiresActualLoopbackEndpoint(t *testing.T) {
	cfg := contract.MCPLoopback{ListenerPort: 8002, BackendPort: 8001}
	for _, test := range []struct {
		address string
		port    int
		ok      bool
	}{{"127.0.0.1", 8001, true}, {"0.0.0.0", 8001, false}, {"127.0.0.1", 8002, false}} {
		raw, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{map[string]interface{}{"route": map[string]interface{}{"cluster": "inbound|8002||", "host_rewrite_literal": "127.0.0.1:8001"}, "name": "inbound|8002||", "load_assignment": map[string]interface{}{"endpoints": []interface{}{map[string]interface{}{"lb_endpoints": []interface{}{map[string]interface{}{"endpoint": map[string]interface{}{"address": map[string]interface{}{"socket_address": map[string]interface{}{"address": test.address, "port_value": test.port}}}}}}}}}}})
		if qualification.ValidMCPLoopbackDump(raw, cfg) != test.ok {
			t.Fatalf("invalid actual upstream %s:%d", test.address, test.port)
		}
	}
}

func TestCanonicalProtectionCannotAuthorizeForeignGuardOrTokenAliases(t *testing.T) {
	disabled := false
	app := corev1.Container{Name: "app", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}
	pod := corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{app, {Name: "istio-proxy"}}, InitContainers: []corev1.Container{optest.MCPGuard("foreign@sha256:" + strings.Repeat("a", 64))}}}
	dep := &appsv1.Deployment{}
	if qualification.ValidateCanonicalPodProtection(pod, dep, "") == nil {
		t.Fatal("unrelated agent can authorize a privileged loader by declaring a digest")
	}
	pod.Spec.InitContainers = nil
	pod.Spec.Volumes = []corev1.Volume{{Name: "alias", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token"}}}}}}}
	pod.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "alias", MountPath: "/token", ReadOnly: true}}
	if qualification.ValidateCanonicalPodProtection(pod, dep, "") == nil {
		t.Fatal("application can alias the protected API token")
	}
}

// Istio 1.29 preserves absent/default proto fields during CLUSTER MERGE. Its
// inbound listener without an application socket uses ORIGINAL_DST and
// CLUSTER_PROVIDED; attaching a static endpoint to that cluster is invalid.
func TestMCPLoopbackReplacesOriginalDestinationCluster(t *testing.T) {
	cfg := contract.MCPLoopback{ListenerPort: 8002, BackendPort: 8001}
	original := map[string]interface{}{
		"name": "inbound|8002||", "type": "ORIGINAL_DST", "lb_policy": "CLUSTER_PROVIDED",
		"connect_timeout": "10s", "original_dst_lb_config": map[string]interface{}{"use_http_header": true},
	}
	// Apply the subset of Istio's ordered CLUSTER operations used here. The
	// original producer emits a MERGE and retains incompatible behavior.
	raw, _ := json.Marshal(install.MCPLoopbackPatch(cfg))
	var one map[string]interface{}
	var patches []map[string]interface{}
	if json.Unmarshal(raw, &one) == nil {
		patches = append(patches, one)
	} else if err := json.Unmarshal(raw, &patches); err != nil {
		t.Fatal(err)
	}
	current := original
	for _, item := range patches {
		match := item["match"].(map[string]interface{})
		if item["applyTo"] != "CLUSTER" || match["context"] != "SIDECAR_INBOUND" || match["cluster"].(map[string]interface{})["name"] != "inbound|8002||" {
			t.Fatal("cluster replacement escaped its exact inbound scope")
		}
		patch := item["patch"].(map[string]interface{})
		value, _ := patch["value"].(map[string]interface{})
		switch patch["operation"] {
		case "REMOVE":
			current = nil
		case "ADD":
			if current != nil {
				t.Fatal("duplicate cluster added")
			}
			current = value
		case "MERGE":
			for key, value := range value {
				current[key] = value
			}
		default:
			t.Fatal("unsupported cluster operation")
		}
	}
	if current["type"] != "STATIC" || current["lb_policy"] != "ROUND_ROBIN" {
		t.Fatalf("loopback endpoint retained incompatible cluster type/LB policy: %v", current)
	}
	if _, exists := current["original_dst_lb_config"]; exists {
		t.Fatal("original destination LB options retained")
	}
	if current["name"] != original["name"] || current["connect_timeout"] != "10s" {
		t.Fatal("replacement lost the route's exact cluster name or bounded connection timeout")
	}
	route := map[string]interface{}{"cluster": "inbound|8002||", "host_rewrite_literal": "127.0.0.1:8001"}
	dump, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{current, route}})
	if !qualification.ValidMCPLoopbackDump(dump, cfg) {
		t.Fatal("valid replacement did not qualify")
	}
	current["type"] = "ORIGINAL_DST"
	dump, _ = json.Marshal(map[string]interface{}{"configs": []interface{}{current, route}})
	if qualification.ValidMCPLoopbackDump(dump, cfg) {
		t.Fatal("incompatible active cluster type qualified")
	}
}

func TestMCPLoopbackRejectsIncompatibleActiveClusterPolicies(t *testing.T) {
	cfg := contract.MCPLoopback{ListenerPort: 8002, BackendPort: 8001}
	patches := install.MCPLoopbackPatch(cfg)
	cluster := patches[1].(map[string]interface{})["patch"].(map[string]interface{})["value"].(map[string]interface{})
	route := map[string]interface{}{"cluster": "inbound|8002||", "host_rewrite_literal": "127.0.0.1:8001"}
	for _, changed := range []map[string]interface{}{
		{"type": "ORIGINAL_DST"}, {"type": 3}, {"lb_policy": "CLUSTER_PROVIDED"},
		{"lbPolicy": "CLUSTER_PROVIDED"}, {"original_dst_lb_config": map[string]interface{}{}},
		{"originalDstLbConfig": map[string]interface{}{}}, {"load_balancing_policy": map[string]interface{}{}},
	} {
		candidate := map[string]interface{}{}
		for key, value := range cluster {
			candidate[key] = value
		}
		for key, value := range changed {
			candidate[key] = value
		}
		dump, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{candidate, route}})
		if qualification.ValidMCPLoopbackDump(dump, cfg) {
			t.Fatalf("incompatible cluster qualified: %v", changed)
		}
	}
	delete(cluster, "type")
	delete(cluster, "lb_policy")
	dump, _ := json.Marshal(map[string]interface{}{"configs": []interface{}{cluster, route}})
	if !qualification.ValidMCPLoopbackDump(dump, cfg) {
		t.Fatal("omitted default STATIC/ROUND_ROBIN proto enums rejected")
	}
}
