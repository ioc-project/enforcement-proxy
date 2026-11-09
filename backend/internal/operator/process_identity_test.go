// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
	"testing"
)

func TestQualifiedRedirectProcessIdentities(t *testing.T) {
	safe := corev1.Pod{Spec: corev1.PodSpec{SecurityContext: &corev1.PodSecurityContext{RunAsUser: ptr.To(int64(65532)), RunAsGroup: ptr.To(int64(65532))}, Containers: []corev1.Container{{Name: "istio-proxy", Image: "qualified-proxy", SecurityContext: &corev1.SecurityContext{RunAsUser: ptr.To(int64(1337)), RunAsGroup: ptr.To(int64(1337))}}, {Name: "app", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: ptr.To(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}}
	if err := validateLocalPodProtection(safe); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*corev1.Pod){
		"container UID exclusion": func(p *corev1.Pod) { p.Spec.Containers[1].SecurityContext.RunAsUser = ptr.To(int64(1337)) },
		"inherited UID exclusion": func(p *corev1.Pod) { p.Spec.SecurityContext.RunAsUser = ptr.To(int64(1337)) },
		"container GID exclusion": func(p *corev1.Pod) { p.Spec.Containers[1].SecurityContext.RunAsGroup = ptr.To(int64(1337)) },
		"inherited GID exclusion": func(p *corev1.Pod) { p.Spec.SecurityContext.RunAsGroup = ptr.To(int64(1337)) },
		"unknown image UID":       func(p *corev1.Pod) { p.Spec.SecurityContext.RunAsUser = nil },
		"unknown image GID":       func(p *corev1.Pod) { p.Spec.SecurityContext.RunAsGroup = nil },
		"proxy override cannot redefine exclusions": func(p *corev1.Pod) {
			p.Spec.Containers[0].SecurityContext.RunAsUser = ptr.To(int64(999))
			p.Spec.Containers[1].SecurityContext.RunAsUser = ptr.To(int64(1337))
		},
		"unsupported proxy GID": func(p *corev1.Pod) { p.Spec.Containers[0].SecurityContext.RunAsGroup = ptr.To(int64(999)) },
	} {
		t.Run(name, func(t *testing.T) {
			p := safe.DeepCopy()
			mutate(p)
			if validateLocalPodProtection(*p) == nil {
				t.Fatal("unqualified redirect process identity accepted")
			}
		})
	}
	p := safe.DeepCopy()
	p.Spec.SecurityContext.FSGroup = ptr.To(int64(1337))
	p.Spec.SecurityContext.SupplementalGroups = []int64{1337}
	if err := validateLocalPodProtection(*p); err != nil {
		t.Fatal(err)
	}
	p = safe.DeepCopy()
	p.Spec.SecurityContext.RunAsUser = ptr.To(int64(1337))
	p.Spec.SecurityContext.RunAsGroup = ptr.To(int64(1337))
	p.Spec.Containers[1].SecurityContext.RunAsUser = ptr.To(int64(65532))
	p.Spec.Containers[1].SecurityContext.RunAsGroup = ptr.To(int64(65532))
	if err := validateLocalPodProtection(*p); err != nil {
		t.Fatal(err)
	}
}

func qualifiedProxyTestSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{RunAsUser: ptr.To(int64(1337)), RunAsGroup: ptr.To(int64(1337))}
}
func qualifiedApplicationTestSecurityContext() *corev1.PodSecurityContext {
	return &corev1.PodSecurityContext{RunAsUser: ptr.To(int64(65532)), RunAsGroup: ptr.To(int64(65532))}
}

func TestQualifiedCNIValidationProcessCannotBecomeApplication(t *testing.T) {
	p := corev1.Pod{Spec: corev1.PodSpec{SecurityContext: qualifiedApplicationTestSecurityContext(), Containers: []corev1.Container{{Name: "istio-proxy", Image: "qualified-proxy", SecurityContext: qualifiedProxyTestSecurityContext()}, {Name: "app"}}, InitContainers: []corev1.Container{{Name: "istio-validation", Image: "qualified-proxy", SecurityContext: qualifiedProxyTestSecurityContext(), Args: []string{"istio-iptables", "--run-validation", "--skip-rule-apply"}}}}}
	if err := validateQualifiedRedirectIdentities(p); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*corev1.Container){
		"shell entrypoint":      func(c *corev1.Container) { c.Command = []string{"sh", "-c"} },
		"different image":       func(c *corev1.Container) { c.Image = "application" },
		"rules apply":           func(c *corev1.Container) { c.Args = []string{"istio-iptables", "--run-validation"} },
		"validation overridden": func(c *corev1.Container) { c.Args = append(c.Args, "--run-validation=false") },
		"rules overridden":      func(c *corev1.Container) { c.Args = append(c.Args, "--skip-rule-apply=false") },
		"restartable process":   func(c *corev1.Container) { c.RestartPolicy = ptr.To(corev1.ContainerRestartPolicyAlways) },
	} {
		t.Run(name, func(t *testing.T) {
			q := p.DeepCopy()
			mutate(&q.Spec.InitContainers[0])
			if validateQualifiedRedirectIdentities(*q) == nil {
				t.Fatal("unqualified initializer accepted")
			}
		})
	}
}

func TestQualifiedRedirectAnnotations(t *testing.T) {
	safe := map[string]string{"traffic.sidecar.istio.io/includeInboundPorts": "*", "traffic.sidecar.istio.io/includeOutboundIPRanges": "*", "traffic.sidecar.istio.io/excludeInboundPorts": "15020", "sidecar.istio.io/interceptionMode": "REDIRECT"}
	if err := validateQualifiedRedirectAnnotations(safe); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"traffic.sidecar.istio.io/excludeOutboundPorts":     "8080",
		"traffic.sidecar.istio.io/includeOutboundPorts":     "443",
		"traffic.sidecar.istio.io/excludeOutboundIPRanges":  "10.0.0.0/8",
		"traffic.sidecar.istio.io/includeOutboundIPRanges":  "127.0.0.0/8",
		"traffic.sidecar.istio.io/excludeInboundPorts":      "8080",
		"traffic.sidecar.istio.io/includeInboundPorts":      "443",
		"traffic.sidecar.istio.io/excludeInterfaces":        "eth0",
		"traffic.sidecar.istio.io/kubevirtInterfaces":       "eth0",
		"traffic.sidecar.istio.io/rerouteVirtualInterfaces": "eth0",
		"sidecar.istio.io/interceptionMode":                 "NONE",
		"sidecar.istio.io/bootstrapOverride":                "owner-config",
		"inject.istio.io/templates":                         "other",
		"proxy.istio.io/config":                             "interceptionMode: NONE",
	} {
		t.Run(key, func(t *testing.T) {
			if validateQualifiedRedirectAnnotations(map[string]string{key: value}) == nil {
				t.Fatal("redirect override accepted")
			}
		})
	}
	for _, key := range []string{"traffic.sidecar.istio.io/includeInboundPorts", "traffic.sidecar.istio.io/includeOutboundIPRanges", "sidecar.istio.io/interceptionMode", "inject.istio.io/templates"} {
		if validateQualifiedRedirectAnnotations(map[string]string{key: ""}) == nil {
			t.Fatalf("explicit empty interception setting accepted: %s", key)
		}
	}

	for _, raw := range []string{`proxyMetadata: {ISTIO_META_INTERCEPTION_MODE: NONE}`, `customConfigFile: /tmp/owner-bootstrap`, `binaryPath: /tmp/owner-proxy`, `proxyBootstrapTemplatePath: /tmp/owner-template`} {
		if validateQualifiedRedirectAnnotations(map[string]string{"proxy.istio.io/config": raw}) == nil {
			t.Fatalf("proxy steering override accepted: %s", raw)
		}
	}
}
