// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestQualifiedRedirectProcessIdentities(t *testing.T) {
	safe := corev1.Pod{Spec: corev1.PodSpec{SecurityContext: &corev1.PodSecurityContext{RunAsUser: ptr.To(int64(65532)), RunAsGroup: ptr.To(int64(65532))}, Containers: []corev1.Container{{Name: "istio-proxy", Image: "qualified-proxy", SecurityContext: &corev1.SecurityContext{RunAsUser: ptr.To(int64(1337)), RunAsGroup: ptr.To(int64(1337))}}, {Name: "app", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: ptr.To(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}}
	if err := qualification.ValidateLocalPodProtection(safe); err != nil {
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
			if qualification.ValidateLocalPodProtection(*p) == nil {
				t.Fatal("unqualified redirect process identity accepted")
			}
		})
	}
	p := safe.DeepCopy()
	p.Spec.SecurityContext.FSGroup = ptr.To(int64(1337))
	p.Spec.SecurityContext.SupplementalGroups = []int64{1337}
	if err := qualification.ValidateLocalPodProtection(*p); err != nil {
		t.Fatal(err)
	}
	p = safe.DeepCopy()
	p.Spec.SecurityContext.RunAsUser = ptr.To(int64(1337))
	p.Spec.SecurityContext.RunAsGroup = ptr.To(int64(1337))
	p.Spec.Containers[1].SecurityContext.RunAsUser = ptr.To(int64(65532))
	p.Spec.Containers[1].SecurityContext.RunAsGroup = ptr.To(int64(65532))
	if err := qualification.ValidateLocalPodProtection(*p); err != nil {
		t.Fatal(err)
	}
}

func TestQualifiedCNIValidationProcessCannotBecomeApplication(t *testing.T) {
	p := corev1.Pod{Spec: corev1.PodSpec{SecurityContext: optest.QualifiedApplicationSecurityContext(), Containers: []corev1.Container{{Name: "istio-proxy", Image: "qualified-proxy", SecurityContext: optest.QualifiedProxySecurityContext()}, {Name: "app"}}, InitContainers: []corev1.Container{{Name: "istio-validation", Image: "qualified-proxy", SecurityContext: optest.QualifiedProxySecurityContext(), Args: []string{"istio-iptables", "--run-validation", "--skip-rule-apply"}}}}}
	if err := qualification.ValidateQualifiedRedirectIdentities(p); err != nil {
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
			if qualification.ValidateQualifiedRedirectIdentities(*q) == nil {
				t.Fatal("unqualified initializer accepted")
			}
		})
	}
}

func TestLocalPodProtectionRejectsMissingContainersAndHostNetwork(t *testing.T) {
	pod := corev1.Pod{}
	if err := qualification.ValidateLocalPodProtection(pod); err == nil {
		t.Fatal("empty Pod accepted")
	}
	pod.Spec.HostNetwork = true
	if err := qualification.ValidateLocalPodProtection(pod); err == nil {
		t.Fatal("hostNetwork accepted")
	}
}

func TestProtectedVolumeAliasesCompareReferencedObjects(t *testing.T) {
	protected := corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "profile"}}}
	projected := corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "profile"}, Items: []corev1.KeyToPath{{Key: "secret", Path: "x"}}}}}}}
	if !qualification.SharesCredentialSource(protected, projected) {
		t.Fatal("projection alias missed")
	}
	if qualification.SharesCredentialSource(corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}, corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}) {
		t.Fatal("independent emptyDirs conflated")
	}
}

func TestApplicationPrivilegeAndIsolationChecks(t *testing.T) {
	disabled := false
	pod := corev1.Pod{Spec: corev1.PodSpec{SecurityContext: optest.QualifiedApplicationSecurityContext(), Containers: []corev1.Container{{Name: "istio-proxy", SecurityContext: optest.QualifiedProxySecurityContext()}, {Name: "app", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}}
	if err := qualification.ValidateLocalPodProtection(pod); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*corev1.Pod){
		"capability added": func(p *corev1.Pod) {
			p.Spec.Containers[1].SecurityContext.Capabilities.Add = []corev1.Capability{"NET_ADMIN"}
		},
		"capabilities retained": func(p *corev1.Pod) { p.Spec.Containers[1].SecurityContext.Capabilities.Drop = nil },
		"privilege escalation": func(p *corev1.Pod) {
			enabled := true
			p.Spec.Containers[1].SecurityContext.AllowPrivilegeEscalation = &enabled
		},
		"privileged":               func(p *corev1.Pod) { enabled := true; p.Spec.Containers[1].SecurityContext.Privileged = &enabled },
		"missing security context": func(p *corev1.Pod) { p.Spec.Containers[1].SecurityContext = nil },
		"host network":             func(p *corev1.Pod) { p.Spec.HostNetwork = true },
		"host PID":                 func(p *corev1.Pod) { p.Spec.HostPID = true },
		"host IPC":                 func(p *corev1.Pod) { p.Spec.HostIPC = true },
		"shared process namespace": func(p *corev1.Pod) { enabled := true; p.Spec.ShareProcessNamespace = &enabled },
		"ephemeral container":      func(p *corev1.Pod) { p.Spec.EphemeralContainers = []corev1.EphemeralContainer{{}} },
		"host path": func(p *corev1.Pod) {
			p.Spec.Volumes = []corev1.Volume{{Name: "host", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}}}
		},
		"protected mount": func(p *corev1.Pod) {
			p.Spec.Containers[1].VolumeMounts = []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/identity"}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			changed := pod.DeepCopy()
			mutate(changed)
			if err := qualification.ValidateLocalPodProtection(*changed); err == nil {
				t.Fatal("unsafe application accepted")
			}
		})
	}
}
