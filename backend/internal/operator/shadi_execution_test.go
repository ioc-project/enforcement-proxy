// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"testing"
)

func TestCanonicalSHADiRejectsAdmittedTrustedExecutionChanges(t *testing.T) {
	r, ids, plan, _, deps, images := shadiFixture(t)
	ctx := context.Background()
	for _, member := range ids.Workloads {
		name, _ := canonicalWorkloadName(member.Reference, "team")
		next, err := canonicalSHADiTemplate(deps[name], member, ids.MASID, "binding", plan, images)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Update(ctx, next); err != nil {
			t.Fatal(err)
		}
		deps[name] = next
	}
	verifier := canonicalSHADiVerifier("team", "binding", plan, images)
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
		service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", Labels: map[string]string{ownerLabel: "binding"}}, Spec: corev1.ServiceSpec{Selector: dep.Spec.Selector.MatchLabels, Ports: []corev1.ServicePort{{Port: int32(target.port), TargetPort: intstr.FromInt(target.port)}}}}
		if err := r.Create(ctx, service); err != nil {
			t.Fatal(err)
		}
		slice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: name + "-endpoints", Namespace: "team", Labels: map[string]string{discoveryv1.LabelServiceName: name}}, AddressType: discoveryv1.AddressTypeIPv4, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{pod.Status.PodIPs[0].IP}, Conditions: discoveryv1.EndpointConditions{Ready: boolPointer(true)}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: pod.Namespace, Name: pod.Name, UID: pod.UID}}}}
		if err := r.Create(ctx, slice); err != nil {
			t.Fatal(err)
		}
	}
	grant, active, err := r.qualifyCanonicalSHADi(ctx, "binding", plan, deps, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if !active || len(grant) != 3 {
		t.Fatalf("complete matching physical generation did not qualify: active=%v grants=%d", active, len(grant))
	}
	mutations := map[string]func(*corev1.Container){
		"command": func(c *corev1.Container) { c.Command = []string{"python3", "-c", "unqualified"} },
		"args":    func(c *corev1.Container) { c.Args = []string{"unqualified"} },
		"lifecycle": func(c *corev1.Container) {
			c.Lifecycle = &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: []string{"python3", "-c", "unqualified"}}}}
		},
		"startup probe": func(c *corev1.Container) {
			c.StartupProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"unqualified"}}}}
		},
		"liveness probe": func(c *corev1.Container) {
			c.LivenessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"unqualified"}}}}
		},
		"readiness probe": func(c *corev1.Container) {
			c.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"unqualified"}}}}
		},
		"environment source": func(c *corev1.Container) {
			c.EnvFrom = []corev1.EnvFromSource{{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "unqualified"}}}}
		},
		"working directory": func(c *corev1.Container) { c.WorkingDir = "/tmp" },
		"volume device": func(c *corev1.Container) {
			c.VolumeDevices = []corev1.VolumeDevice{{Name: "unqualified", DevicePath: "/dev/unqualified"}}
		},
		"restart policy": func(c *corev1.Container) { p := corev1.ContainerRestartPolicyAlways; c.RestartPolicy = &p },
	}
	for owner, pod := range podByOwner {
		for index, c := range pod.Spec.Containers {
			if c.Name != "verifier" {
				if _, trusted := plan.SHADi.Hosts[c.Name]; !trusted {
					continue
				}
			}
			for name, mutate := range mutations {
				t.Run(owner+"/"+c.Name+"/"+name, func(t *testing.T) {
					original := &corev1.Pod{}
					if err := r.Get(ctx, client.ObjectKeyFromObject(pod), original); err != nil {
						t.Fatal(err)
					}
					changed := original.DeepCopy()
					mutate(&changed.Spec.Containers[index])
					if err := r.Update(ctx, changed); err != nil {
						t.Fatal(err)
					}
					_, active, err := r.qualifyCanonicalSHADi(ctx, "binding", plan, deps, verifier)
					if err != nil || active {
						t.Errorf("admitted trusted execution mutation qualified: active=%v err=%v", active, err)
					}
					current := &corev1.Pod{}
					if err := r.Get(ctx, client.ObjectKeyFromObject(pod), current); err != nil {
						t.Fatal(err)
					}
					current.Spec = *original.Spec.DeepCopy()
					if err := r.Update(ctx, current); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

func TestSHADiExecutionAcceptsOnlyAPIProbeDefaults(t *testing.T) {
	expected := corev1.Container{ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Port: intstr.FromInt(8080)}}}}
	actual := expected.DeepCopy()
	actual.ReadinessProbe.TimeoutSeconds = 1
	actual.ReadinessProbe.PeriodSeconds = 10
	actual.ReadinessProbe.SuccessThreshold = 1
	actual.ReadinessProbe.FailureThreshold = 3
	actual.ReadinessProbe.HTTPGet.Path = "/"
	actual.ReadinessProbe.HTTPGet.Scheme = corev1.URISchemeHTTP
	if !matchingSHADiExecution(*actual, expected) {
		t.Fatal("normal API defaults rejected")
	}
	actual.ReadinessProbe.TimeoutSeconds = 2
	if matchingSHADiExecution(*actual, expected) {
		t.Fatal("changed execution deadline accepted as default")
	}
}
