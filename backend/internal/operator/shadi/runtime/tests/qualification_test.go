// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestCanonicalSHADiPlansCanonicalMCPAndPrivatePlacement(t *testing.T) {
	_, ids, plan, _, deps, images := optest.SHADiFixture(t)
	if len(plan.SHADi.Routes) != 1 || plan.SHADi.Routes[0].Protocol != "mcp" {
		t.Fatal("missing native MCP generated route")
	}
	if plan.SHADi.Hosts["tools-host"].Identity.AgentID != "canonical-tools" {
		t.Fatal("MCP canonical ID replaced with host alias")
	}
	var member reconciler.WorkloadIdentity
	for _, entry := range ids.Workloads {
		if entry.Kind == reconciler.AgentResource {
			member = entry
		}
	}
	next, err := shadiruntime.Template(deps["agent"], member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	if next.Spec.Template.Spec.AutomountServiceAccountToken == nil || *next.Spec.Template.Spec.AutomountServiceAccountToken {
		t.Fatal("application has automatic API token")
	}
	if len(next.Spec.Template.Spec.InitContainers) != 2 || next.Spec.Template.Spec.InitContainers[0].Name != "ioc-node-guard-wait" || next.Spec.Template.Spec.InitContainers[1].Name != shadiadapter.InitName("planner-mcp") {
		t.Fatal("missing trusted credential wait initializer")
	}
	host := next.Spec.Template.Spec.Containers[1]
	if host.VolumeMounts[0].MountPath != "/credentials" || !host.VolumeMounts[0].ReadOnly {
		t.Fatal("host credential mount is not private read-only")
	}
	app := next.Spec.Template.Spec.Containers[0]
	foundIPC := false
	for _, m := range app.VolumeMounts {
		if strings.HasPrefix(m.Name, "shadi-cred-") || m.Name == "ioc-api" {
			t.Fatal("application received trusted credentials")
		}
		if m.MountPath == "/run/mcp" {
			foundIPC = true
		}
	}
	if !foundIPC {
		t.Fatal("missing supported application IPC integration")
	}
	again, err := shadiruntime.Template(next, member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(next.Spec.Template, again.Spec.Template) {
		t.Fatal("stable setup rolls workload on each poll")
	}
}

func TestCanonicalSHADiDoesNotQualifyGenerationWithoutPods(t *testing.T) {
	r, _, plan, _, deps, images := optest.SHADiFixture(t)
	verifier := shadiruntime.Verifier("team", "binding", plan, images)
	if err := r.Create(context.Background(), verifier); err != nil {
		t.Fatal(err)
	}
	_, active, err := r.Qualify(context.Background(), "binding", plan, deps, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if active {
		t.Fatal("configuration-only generation became active")
	}
}

func TestCanonicalSHADiQualifiesOnlyMatchingReadyPhysicalGeneration(t *testing.T) {
	r, ids, plan, _, deps, images := optest.SHADiFixture(t)
	ctx := context.Background()
	for _, member := range ids.Workloads {
		name, _ := kube.WorkloadName(member.Reference, "team")
		next, err := shadiruntime.Template(deps[name], member, ids.MASID, "binding", plan, images)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Update(ctx, next); err != nil {
			t.Fatal(err)
		}
		deps[name] = next
	}
	verifier := shadiruntime.Verifier("team", "binding", plan, images)
	verifier.UID = "verifier-uid"
	if err := r.Create(ctx, verifier); err != nil {
		t.Fatal(err)
	}
	owners := map[string]*appsv1.Deployment{}
	for name, dep := range deps {
		owners[name] = dep
	}
	owners[verifier.Name] = verifier
	podByOwner := map[string]*corev1.Pod{}
	index := 1
	for name, dep := range owners {
		dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}
		if err := r.Status().Update(ctx, dep); err != nil {
			t.Fatal(err)
		}
		controller := true
		rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: name + "-rs", Namespace: "team", UID: types.UID(name + "-rs-uid"), OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: name, UID: dep.UID, Controller: &controller}}}}
		if err := r.Create(ctx, rs); err != nil {
			t.Fatal(err)
		}
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name + "-ready", Namespace: "team", UID: types.UID(name + "-ready-uid"), Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: dep.Spec.Template.Spec, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "10.0.0." + string(rune('0'+index))}}}}
		index++
		for _, c := range pod.Spec.Containers {
			pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{Name: c.Name, Ready: true})
		}
		for _, c := range pod.Spec.InitContainers {
			pod.Status.InitContainerStatuses = append(pod.Status.InitContainerStatuses, corev1.ContainerStatus{Name: c.Name, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}})
		}
		if name != verifier.Name {
			optest.SignGuardReceipt(t, pod)
		}
		if err := r.Create(ctx, pod); err != nil {
			t.Fatal(err)
		}
		podByOwner[name] = pod
	}
	selected := map[string]struct {
		owner string
		port  int
	}{"binding-verifier": {verifier.Name, 8443}}
	for name, h := range plan.SHADi.Hosts {
		if h.Role != "client" {
			selected[name] = struct {
				owner string
				port  int
			}{h.Workload, h.ListenPort}
		}
	}
	for name, target := range selected {
		dep := owners[target.owner]
		pod := podByOwner[target.owner]
		service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", Labels: map[string]string{kube.OwnerLabel: "binding"}}, Spec: corev1.ServiceSpec{Selector: dep.Spec.Selector.MatchLabels, Ports: []corev1.ServicePort{{Port: int32(target.port), TargetPort: intstr.FromInt(target.port)}}}}
		if err := r.Create(ctx, service); err != nil {
			t.Fatal(err)
		}
		slice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: name + "-endpoints", Namespace: "team", Labels: map[string]string{discoveryv1.LabelServiceName: name}}, AddressType: discoveryv1.AddressTypeIPv4, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{pod.Status.PodIPs[0].IP}, Conditions: discoveryv1.EndpointConditions{Ready: boolPointer(true)}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: pod.Namespace, Name: pod.Name, UID: pod.UID}}}}
		if err := r.Create(ctx, slice); err != nil {
			t.Fatal(err)
		}
	}
	grant, active, err := r.Qualify(ctx, "binding", plan, deps, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if !active || len(grant) != 3 {
		t.Fatalf("complete matching physical generation did not qualify: active=%v grants=%d", active, len(grant))
	}
	pod := podByOwner["agent"]
	pod.Spec.Containers[0].VolumeMounts = append(pod.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: "ioc-api", MountPath: "/stolen-api"})
	if err := r.Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if _, active, err := r.Qualify(ctx, "binding", plan, deps, verifier); err != nil || active {
		t.Fatalf("admission drift was not rejected: active=%v error=%v", active, err)
	}
}

func boolPointer(v bool) *bool { return &v }
