// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Start with native application input so prerequisite failures exercise the
// production entry point before any generated workload has been staged.
func canonicalInputFixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *corev1.ConfigMap) {
	t.Helper()
	r, c, dep, _ := fixture(t)
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	dep.Spec.Template.Spec.ServiceAccountName = "source"
	dep.Spec.Template.Spec.SecurityContext = qualifiedApplicationTestSecurityContext()
	dep.Spec.Template.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{AllowPrivilegeEscalation: boolPointer(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "OPENAI_BASE_URL", Value: "http://provider:8000/v1"}}
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: r.Config.Namespace, Name: "canonical", UID: "config-uid", Labels: map[string]string{IdentityConfigLabel: "true"}}, Data: map[string]string{"namespace": "team", "adapter": "envoy", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-src\nexternal_destinations:\n- setting: OPENAI_BASE_URL\n  agent_id: canonical-provider\n"}}
	if err := c.Create(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	return r, c, dep, source
}

func canonicalPodFixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *corev1.Pod, *corev1.ConfigMap) {
	t.Helper()
	r, c, dep, source := canonicalStageFixture(t)
	r.Probe = qualificationProbe{}
	binding := Object(BindingGVK, dep.Namespace, BindingName(source.Name, dep.Name))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	binding.SetUID("binding-uid")
	if err := c.Update(context.Background(), binding); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	controller := true
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: dep.Namespace, UID: "rs-uid", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: dep.UID, Controller: &controller}}}}
	if err := c.Create(context.Background(), rs); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "agent-a", Namespace: dep.Namespace, UID: "pod-uid", Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: *dep.Spec.Template.Spec.DeepCopy(), Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.2"}}, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "istio-proxy", SecurityContext: qualifiedProxyTestSecurityContext(), Image: r.Config.Release.ProxyImage, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "ioc-profile", MountPath: "/etc/sidecar/profile", ReadOnly: true}, {Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins", ReadOnly: true}, {Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}}})
	if err := c.Create(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	return r, c, dep, pod, source
}

func TestCanonicalInvalidPrerequisitesNeverPatchWorkload(t *testing.T) {
	for _, kind := range []string{"abi", "plaintext", "immutable image"} {
		t.Run(kind, func(t *testing.T) {
			r, c, dep, source := canonicalInputFixture(t)
			before := dep.Spec.DeepCopy()
			switch kind {
			case "abi":
				r.Config.Release.ABIQualified = false
			case "plaintext":
				r.Config.AllowInsecureDevelopment = false
			case "immutable image":
				r.Config.Release.ProxyImage = "registry/proxy:mutable"
			}
			canonicalReconcile(t, r, source.Name)
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, &dep.Spec) {
				t.Fatal("invalid prerequisites patched workload")
			}
			binding := Object(BindingGVK, dep.Namespace, BindingName(source.Name, dep.Name))
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			if condition(binding, "Qualified") != "False" {
				t.Fatal("invalid prerequisites did not fail closed")
			}
		})
	}
}

func TestCanonicalRevokesRewrittenAdmittedPodAndRestoresFreshLease(t *testing.T) {
	r, c, dep, pod, source := canonicalPodFixture(t)
	binding := Object(BindingGVK, dep.Namespace, BindingName(source.Name, dep.Name))
	gate := func() map[string]interface{} {
		t.Helper()
		if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		value, _, err := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if gate()["revoked"] != false {
		t.Fatal("qualified actual Pod was not admitted")
	}
	before := dep.Spec.DeepCopy()
	pristine := pod.DeepCopy()
	for i := range pod.Spec.Volumes {
		if pod.Spec.Volumes[i].Name == "ioc-pod" {
			pod.Spec.Volumes[i].DownwardAPI.Items[1].FieldRef.FieldPath = "metadata.name"
		}
	}
	if err := c.Update(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if value := gate(); value["revoked"] != true {
		t.Fatalf("admission rewrite retained lease: %+v", value)
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(pod), pod); err != nil {
		t.Fatal(err)
	}
	pod.Spec = pristine.Spec
	if err := c.Update(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if gate()["revoked"] != false {
		t.Fatal("requalified current Pod did not regain lease")
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &dep.Spec) {
		t.Fatal("lease revocation rolled the workload")
	}
}

func TestCanonicalWatchMappingUsesProductionNamespaceScope(t *testing.T) {
	r, c, dep, source := canonicalStageFixture(t)
	other := source.DeepCopy()
	other.Name = "other"
	other.ResourceVersion = ""
	other.UID = "other-uid"
	other.Data["namespace"] = "elsewhere"
	other.Data["identity.yaml"] = strings.ReplaceAll(other.Data["identity.yaml"], "team/Deployment:agent", "elsewhere/Deployment:agent")
	if err := c.Create(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		object client.Object
		want   []string
	}{
		{"workload", dep, []string{source.Name}},
		{"pod", &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "pod"}}, []string{source.Name}},
		{"secret", &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "rotated"}}, []string{source.Name}},
		{"runtime", &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}}, []string{source.Name, other.Name}},
		{"other namespace", &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "elsewhere", Name: "peer"}}, []string{other.Name}},
		{"outside scope", &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "unrelated", Name: "secret"}}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := r.requestsForObject(context.Background(), tt.object)
			var got []string
			for _, request := range requests {
				if request.Namespace != r.Config.Namespace {
					t.Fatalf("wrong controller namespace: %v", request)
				}
				got = append(got, strings.TrimPrefix(request.Name, identityRequestPrefix))
			}
			sort.Strings(got)
			sort.Strings(tt.want)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("requests = %v; want %v", got, tt.want)
			}
		})
	}
}
