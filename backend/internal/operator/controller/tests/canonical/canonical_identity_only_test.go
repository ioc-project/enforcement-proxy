// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
	envoydiscovery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func TestCanonicalRouteFreeMemberGetsIdentityWithExplicitZeroCoverage(t *testing.T) {
	ctx := context.Background()
	r, c, governed, source := fixture.CanonicalInputFixture(t)
	baselineIDs, err := reconciler.DecodeIdentity(strings.NewReader(source.Data["identity.yaml"]))
	if err != nil {
		t.Fatal(err)
	}
	baseline, _, _, err := (&envoydiscovery.Discovery{Reader: r, Config: r.Config}).BuildTopology(ctx, "team", baselineIDs)
	if err != nil {
		t.Fatal(err)
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "team"}, Spec: corev1.ServiceSpec{Selector: governed.Spec.Template.Labels, Ports: []corev1.ServicePort{{Port: 8000}}}}
	if err := c.Create(ctx, service); err != nil {
		t.Fatal(err)
	}
	caller := governed.DeepCopy()
	caller.Name, caller.UID, caller.ResourceVersion = "caller", "caller-owner", ""
	caller.Spec.Selector.MatchLabels = map[string]string{"app": "caller"}
	caller.Spec.Template.Labels = map[string]string{"app": "caller"}
	caller.Spec.Template.Spec.ServiceAccountName = "caller"
	caller.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "NOA_MODERATOR_URL", Value: "http://agent:8000/ask"}}
	if err := c.Create(ctx, caller); err != nil {
		t.Fatal(err)
	}
	source.Data["identity.yaml"] = strings.Replace(source.Data["identity.yaml"], "external_destinations:", "- workload_ref: kubernetes:team/Deployment:caller\n  kind: agent\n  agent_id: canonical-caller\nexternal_destinations:", 1)
	if err := c.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	ids, err := reconciler.DecodeIdentity(strings.NewReader(source.Data["identity.yaml"]))
	if err != nil {
		t.Fatal(err)
	}
	profiles, _, unsupported, err := (&envoydiscovery.Discovery{Reader: r, Config: r.Config}).BuildTopology(ctx, "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	var beforeProfile, afterProfile envoy.SidecarSpec
	if err := json.Unmarshal([]byte(baseline[governed.Name]), &beforeProfile); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(profiles[governed.Name]), &afterProfile); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeProfile.Mediation.Inbound.Routes, afterProfile.Mediation.Inbound.Routes) || !reflect.DeepEqual(beforeProfile.Mediation.Outbound.Routes, afterProfile.Mediation.Outbound.Routes) {
		t.Fatal("route-free member changed governed business routes")
	}
	if len(afterProfile.Mediation.Inbound.ControlRoutes) != 2 {
		t.Fatal("missing certificate-bound ingress controls")
	}

	var spec envoy.SidecarSpec
	if err := json.Unmarshal([]byte(profiles["caller"]), &spec); err != nil {
		t.Fatalf("route-free member has no profile: %v", err)
	}
	if len(spec.Mediation.Inbound.Routes)+len(spec.Mediation.Outbound.Routes) != 0 || !reflect.DeepEqual(unsupported["caller"], []string{"NoSupportedMediatedConnection"}) {
		t.Fatal("route-free member acquired mediated coverage")
	}
	if _, err := fixture.ParseProfile(profiles["caller"], ids.MASID, true); err == nil {
		t.Fatal("strict profile parser accepted an empty profile")
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(caller), caller); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, item := range caller.Spec.Template.Spec.Containers[0].Env {
		env[item.Name] = item.Value
	}
	if env["AGENT_ID"] != "canonical-caller" || env["MAS_ID"] != "canonical-mas" || env["WORKSPACE"] != "default" || env["NOA_MODERATOR_URL"] != "http://agent:8000/ask" {
		t.Fatalf("wrong caller environment: %v", env)
	}
	binding := fixture.Object(fixture.BindingGVK, caller.Namespace, fixture.BindingName(source.Name, caller.Name))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked"); !revoked {
		t.Fatal("unstaged Pods received a grant")
	}
	binding.SetUID("caller-binding")
	if err := c.Update(ctx, binding); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(caller), caller); err != nil {
		t.Fatal(err)
	}
	r.Probe = fixture.QualificationProbe{}
	controller := true
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "caller-rs", Namespace: caller.Namespace, UID: "caller-rs", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: caller.UID, Controller: &controller}}}}
	if err := c.Create(ctx, rs); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "caller-a", Namespace: caller.Namespace, UID: "caller-pod", Labels: caller.Spec.Template.Labels, Annotations: caller.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: *caller.Spec.Template.Spec.DeepCopy(), Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.3"}}, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "istio-proxy", SecurityContext: fixture.QualifiedProxyTestSecurityContext(), Image: r.Config.Release.ProxyImage, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "ioc-profile", MountPath: "/etc/sidecar/profile", ReadOnly: true}, {Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins", ReadOnly: true}, {Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}}})
	fixture.SignGuardReceipt(t, pod)
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	caller.Status = appsv1.DeploymentStatus{ObservedGeneration: caller.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
	if err := c.Status().Update(ctx, caller); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked"); revoked {
		t.Fatal("qualified actual caller did not receive a physical lease")
	}
	mediated, _, _ := unstructured.NestedInt64(binding.Object, "status", "coverage", "mediated")
	phase, _, _ := unstructured.NestedString(binding.Object, "status", "phase")
	if mediated != 0 || phase != "Prepared" || fixture.Condition(binding, "Qualified") != "False" || fixture.Condition(binding, "ProxyReady") != "True" {
		t.Fatalf("unmediated member reported active coverage: %v", binding.Object["status"])
	}
	pristine := pod.DeepCopy()
	for _, tamper := range []struct {
		name  string
		apply func(*corev1.Pod)
	}{
		{"identity", func(p *corev1.Pod) {
			for i := range p.Spec.Containers[0].Env {
				if p.Spec.Containers[0].Env[i].Name == "AGENT_ID" {
					p.Spec.Containers[0].Env[i].Value = "forged"
				}
			}
		}},
		{"owner UID", func(p *corev1.Pod) { p.OwnerReferences[0].UID = "other-replica" }},
		{"proxy artifact", func(p *corev1.Pod) { p.Spec.Containers[len(p.Spec.Containers)-1].Image = "untrusted:latest" }},
	} {
		t.Run(tamper.name, func(t *testing.T) {
			tamper.apply(pod)
			if err := c.Update(ctx, pod); err != nil {
				t.Fatal(err)
			}
			fixture.CanonicalReconcile(t, r, source.Name)
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			if revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked"); !revoked {
				t.Fatal("unqualified caller retained physical lease")
			}
			pod.Spec = *pristine.Spec.DeepCopy()
			pod.OwnerReferences = append([]metav1.OwnerReference(nil), pristine.OwnerReferences...)
			if err := c.Update(ctx, pod); err != nil {
				t.Fatal(err)
			}
			fixture.CanonicalReconcile(t, r, source.Name)
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			if revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked"); revoked {
				t.Fatal("restored actual caller did not regain physical lease")
			}
		})
	}
	previous, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	if err := c.Get(ctx, client.ObjectKeyFromObject(caller), caller); err != nil {
		t.Fatal(err)
	}
	caller.Spec.Template.Spec.Containers[0].Env = append(caller.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: "OPENAI_BASE_URL", Value: "http://provider:8000/v1"})
	if err := c.Update(ctx, caller); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	next, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked")
	if next == previous || !revoked {
		t.Fatal("new mediated topology reused route-free Pod admission")
	}
}

func TestCanonicalAllRouteFreeMembersStayUnstaged(t *testing.T) {
	r, c, dep, source := fixture.CanonicalInputFixture(t)
	dep.Spec.Template.Spec.Containers[0].Env = nil
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	before := dep.Spec.DeepCopy()
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &dep.Spec) {
		t.Fatal("all-empty MAS was staged")
	}
	ids, err := reconciler.DecodeIdentity(strings.NewReader(source.Data["identity.yaml"]))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := (&envoydiscovery.Discovery{Reader: r, Config: r.Config}).BuildTopology(context.Background(), "team", ids); err == nil {
		t.Fatal("all-empty MAS was accepted")
	}
}

func TestCanonicalLastSupportedConnectionRemovalRevokesExistingLease(t *testing.T) {
	r, c, dep, _, source := fixture.CanonicalPodFixture(t)
	ctx := context.Background()
	for i, item := range dep.Spec.Template.Spec.Containers[0].Env {
		if item.Name == "OPENAI_BASE_URL" {
			dep.Spec.Template.Spec.Containers[0].Env = append(dep.Spec.Template.Spec.Containers[0].Env[:i], dep.Spec.Template.Spec.Containers[0].Env[i+1:]...)
			break
		}
	}
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	before := dep.Spec.DeepCopy()
	fixture.CanonicalReconcile(t, r, source.Name)
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked"); !revoked {
		t.Fatal("all-empty MAS retained its prior physical lease")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &dep.Spec) {
		t.Fatal("suspended all-empty MAS changed existing protection")
	}
}
