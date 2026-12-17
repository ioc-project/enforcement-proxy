// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
	envoydiscovery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	participants "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/participants"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func TestCanonicalGroupBarrierRequiresCurrentNativeDestinationAndEndpoints(t *testing.T) {
	ctx := context.Background()
	r, c, source, cm := fixture.CanonicalStageFixture(t)
	r.Probe = fixture.NativeOnlyProbe{}
	disabled := false
	target := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "peer", Namespace: "team", UID: "peer-owner"}, Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "peer"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "peer"}}, Spec: corev1.PodSpec{SecurityContext: fixture.QualifiedApplicationTestSecurityContext(), ServiceAccountName: "peer", Containers: []corev1.Container{{Name: "app", Image: "app:test", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}}}}
	if err := c.Create(ctx, target); err != nil {
		t.Fatal(err)
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "peer", Namespace: "team"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "peer"}, Ports: []corev1.ServicePort{{Port: 8000}}}}
	if err := c.Create(ctx, service); err != nil {
		t.Fatal(err)
	}
	source.Spec.Template.Spec.Containers[0].Env = append(source.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: "A2A_HTTP_URLS", Value: `{"peer":"http://peer:8000"}`})
	if err := c.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	ids := reconciler.IdentityConfig{Workspace: "default", MASID: "canonical-mas", Workloads: []reconciler.WorkloadIdentity{{Reference: "kubernetes:team/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "canonical-src"}, {Reference: "kubernetes:team/Deployment:peer", Kind: reconciler.AgentResource, AgentID: "canonical-peer"}}, ExternalDestinations: []reconciler.ExternalIdentity{{Setting: "OPENAI_BASE_URL", AgentID: "canonical-provider"}}}
	raw, _ := json.Marshal(ids)
	cm.Data["identity.yaml"] = string(raw)
	if err := c.Update(ctx, cm); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, cm.Name)
	for _, workload := range []string{"agent", "peer"} {
		binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(cm.Name, workload))
		if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		binding.SetUID(types.UID("binding-" + workload))
		if err := c.Update(ctx, binding); err != nil {
			t.Fatal(err)
		}
	}
	fixture.CanonicalReconcile(t, r, cm.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(cm), cm); err != nil {
		t.Fatal(err)
	}
	profiles, members, _, err := (&envoydiscovery.Discovery{Reader: r, Config: r.Config}).BuildTopology(ctx, "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	revision, _ := ids.Revision()
	local := &participants.Barrier{Reader: r, Config: r.Config, Probe: r.Probe, Plan: participants.Plan{Source: cm, IDs: ids, Profiles: profiles, Members: members, Revision: revision}}
	parsed, err := fixture.ParseProfile(profiles["agent"], ids.MASID, true)
	if err != nil {
		t.Fatal(err)
	}
	if ready, err := local.Qualify(ctx, "agent", parsed); err != nil || ready {
		t.Fatalf("unqualified destination released source: ready=%v err=%v", ready, err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(target), target); err != nil {
		t.Fatal(err)
	}
	target.Status = appsv1.DeploymentStatus{ObservedGeneration: target.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}
	if err := c.Status().Update(ctx, target); err != nil {
		t.Fatal(err)
	}
	controller := true
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "peer-rs", Namespace: "team", UID: "peer-rs", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: target.UID, Controller: &controller}}}}
	if err := c.Create(ctx, rs); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "peer-pod", Namespace: "team", UID: "peer-pod", Labels: target.Spec.Template.Labels, Annotations: target.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: *target.Spec.Template.Spec.DeepCopy(), Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.3"}}, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "istio-proxy", SecurityContext: fixture.QualifiedProxyTestSecurityContext(), Image: r.Config.Release.ProxyImage, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "ioc-profile", MountPath: "/etc/sidecar/profile", ReadOnly: true}, {Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins", ReadOnly: true}, {Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}}})
	fixture.SignGuardReceipt(t, pod)
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if ready, err := local.Qualify(ctx, "agent", parsed); err != nil || ready {
		t.Fatalf("missing endpoint observation released source: ready=%v err=%v", ready, err)
	}
	endpointPort := int32(8000)
	endpointReady := true
	slice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "peer", Namespace: "team", Labels: map[string]string{discoveryv1.LabelServiceName: "peer"}}, AddressType: discoveryv1.AddressTypeIPv4, Ports: []discoveryv1.EndpointPort{{Port: &endpointPort}}, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.3"}, Conditions: discoveryv1.EndpointConditions{Ready: &endpointReady}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: "team", Name: pod.Name, UID: pod.UID}}}}
	if err := c.Create(ctx, slice); err != nil {
		t.Fatal(err)
	}
	if ready, err := local.Qualify(ctx, "agent", parsed); err != nil || !ready {
		t.Fatalf("current native destination did not release source: ready=%v err=%v", ready, err)
	}
	// The destination is checked both as an adopted owner and as a route peer.
	// One canonical cycle must not repeat its expensive native admin probes.
	counter := &countingObservationProbe{ready: true}
	r.Probe = counter
	fixture.CanonicalReconcile(t, r, cm.Name) // First publish the new Pod membership/profile.
	// The fake API does not assign UIDs to controller-created ConfigMaps.
	profile := &corev1.ConfigMap{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: "team", Name: fixture.BindingName(cm.Name, "peer") + "-profile"}, profile); err != nil {
		t.Fatal(err)
	}
	profile.UID = "peer-profile"
	if err := c.Update(ctx, profile); err != nil {
		t.Fatal(err)
	}
	counter.calls = 0
	fixture.CanonicalReconcile(t, r, cm.Name)
	if counter.calls != 1 {
		t.Fatalf("one cycle probed an unchanged destination %d times", counter.calls)
	}
	fixture.CanonicalReconcile(t, r, cm.Name)
	if counter.calls != 2 {
		t.Fatalf("next cycle reused a previous native observation: %d probes", counter.calls)
	}
	wrongPort := int32(9000)
	slice.Ports[0].Port = &wrongPort
	if err := c.Update(ctx, slice); err != nil {
		t.Fatal(err)
	}
	if ready, err := local.Qualify(ctx, "agent", parsed); err != nil || ready {
		t.Fatalf("wrong EndpointSlice port released source: %v %v", ready, err)
	}
	if _, _, _, err := (&envoydiscovery.Discovery{Reader: r, Config: r.Config}).BuildTopology(ctx, "team", ids); err == nil {
		t.Fatal("wrong EndpointSlice port entered generated topology")
	}
	slice.Ports[0].Port = &endpointPort
	if err := c.Update(ctx, slice); err != nil {
		t.Fatal(err)
	}
	// A current installed proxy is insufficient if the participant's canonical
	// application identity was changed after admission.
	pod.Spec.Containers[0].Env = append(pod.Spec.Containers[0].Env, corev1.EnvVar{Name: "AGENT_ID", Value: "foreign"})
	if err := c.Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if ready, err := local.Qualify(ctx, "agent", parsed); err != nil || ready {
		t.Fatalf("rewritten destination identity released source: ready=%v err=%v", ready, err)
	}
}

func TestCanonicalParticipantBarrierDoesNotInventExternalOwner(t *testing.T) {
	r, _, _, cm := fixture.CanonicalStageFixture(t)
	barrier := &participants.Barrier{Reader: r, Config: r.Config, Probe: r.Probe, Plan: participants.Plan{Source: cm, Members: map[string]reconciler.WorkloadIdentity{}}}
	spec := envoy.SidecarSpec{Mediation: &envoy.MediationSpec{Outbound: &envoy.DirectionSpec{Routes: []envoy.Route{{Protocol: "llm", DestinationAgentID: "owner-supplied-provider"}}}}}
	if ready, err := barrier.Qualify(context.Background(), "agent", spec); err != nil || !ready {
		t.Fatalf("external declaration was converted into a local registry/name lookup: %v %v", ready, err)
	}
}

type countingObservationProbe struct {
	fixture.QualificationProbe
	calls int
	ready bool
	err   error
}

func (p *countingObservationProbe) Check(context.Context, corev1.Pod, fixture.Release) (bool, bool, error) {
	p.calls++
	return p.ready, true, p.err
}

type projectionProbe struct {
	fixture.QualificationProbe
	mounted  string
	expected string
	pod      string
}

func (p *projectionProbe) CheckProjection(_ context.Context, pod corev1.Pod, expected string) error {
	p.expected, p.pod = expected, pod.Name
	if expected == "" || p.mounted != expected {
		return errors.New("identity pending")
	}
	return nil
}

func TestCanonicalWaitsForProjectedLocalIdentity(t *testing.T) {
	r, c, dep, pod, source := fixture.CanonicalPodFixture(t)
	dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
	if err := c.Status().Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	probe := &projectionProbe{mounted: "stale"}
	r.Probe = probe
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	verify := func(active bool) {
		t.Helper()
		fixture.CanonicalReconcile(t, r, source.Name)
		if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		phase, _, _ := unstructured.NestedString(binding.Object, "status", "phase")
		if (phase == "Active") != active {
			t.Fatalf("phase %q, want active=%v", phase, active)
		}
	}
	verify(false)
	if probe.pod != pod.Name || probe.expected == "" || !json.Valid([]byte(probe.expected)) {
		t.Fatal("missing expected identity or wrong replica")
	}
	probe.mounted = probe.expected
	verify(true)
	probe.mounted = ""
	verify(false)
}
