// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell_test

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"

	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
)

func TestDeploymentComparisonAcceptsAPIDefaultsButRejectsProtectedDrift(t *testing.T) {
	b := &unstructured.Unstructured{}
	b.SetName("binding")
	b.SetNamespace("team")
	b.SetUID("binding-uid")
	desired := nativeopenshell.Deployment(b, "client", "image@sha256:digest", "generation")
	desired.Spec.Template.Spec.Containers[0].ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/readyz", Port: intstr.FromInt(8081)}}}
	desired.Spec.Template.Spec.Volumes = append(desired.Spec.Template.Spec.Volumes, nativeopenshell.ConfigMapVolume("config", "configuration"))
	desired.Spec.Template.Spec.ServiceAccountName = "binding-client"
	actual := desired.DeepCopy()
	actual.Spec.RevisionHistoryLimit = int32Pointer(10)
	actual.Spec.ProgressDeadlineSeconds = int32Pointer(600)
	percent := intstr.FromString("25%")
	actual.Spec.Strategy = appsv1.DeploymentStrategy{Type: appsv1.RollingUpdateDeploymentStrategyType, RollingUpdate: &appsv1.RollingUpdateDeployment{MaxSurge: &percent, MaxUnavailable: &percent}}
	pod := &actual.Spec.Template.Spec
	pod.DeprecatedServiceAccount = pod.ServiceAccountName
	grace := int64(30)
	links := true
	pod.RestartPolicy = corev1.RestartPolicyAlways
	pod.DNSPolicy = corev1.DNSClusterFirst
	pod.SchedulerName = corev1.DefaultSchedulerName
	pod.TerminationGracePeriodSeconds = &grace
	pod.EnableServiceLinks = &links
	container := &pod.Containers[0]
	container.TerminationMessagePath = corev1.TerminationMessagePathDefault
	container.TerminationMessagePolicy = corev1.TerminationMessageReadFile
	probe := container.ReadinessProbe
	probe.TimeoutSeconds = 1
	probe.PeriodSeconds = 10
	probe.SuccessThreshold = 1
	probe.FailureThreshold = 3
	probe.HTTPGet.Scheme = corev1.URISchemeHTTP
	mode := int32(0644)
	pod.Volumes[1].ConfigMap.DefaultMode = &mode
	if !nativeopenshell.DeploymentSpecMatches(actual.Spec, desired.Spec) {
		t.Fatal("ordinary API defaults cause perpetual native rollout")
	}
	pod.DeprecatedServiceAccount = "foreign-account"
	if nativeopenshell.DeploymentSpecMatches(actual.Spec, desired.Spec) {
		t.Fatal("conflicting service-account alias ignored")
	}
	pod.DeprecatedServiceAccount = pod.ServiceAccountName
	actual.Spec.Template.Spec.Containers[0].Image = "foreign-image"
	if nativeopenshell.DeploymentSpecMatches(actual.Spec, desired.Spec) {
		t.Fatal("protected runtime image drift ignored")
	}
}

func TestServiceComparisonNormalizesOnlyPortDefaults(t *testing.T) {
	desired := corev1.ServiceSpec{Selector: map[string]string{"binding": "native"}, Ports: []corev1.ServicePort{{Port: 8080, TargetPort: intstr.FromInt(8080)}}}
	actual := desired.DeepCopy()
	actual.Ports[0].Protocol = corev1.ProtocolTCP
	actual.ClusterIP = "10.0.0.1"
	actual.Type = corev1.ServiceTypeClusterIP
	if !nativeopenshell.ServiceSpecMatches(*actual, desired) {
		t.Fatal("allocated address or protocol default causes a patch")
	}
	actual.Ports[0].TargetPort = intstr.FromInt(9000)
	if nativeopenshell.ServiceSpecMatches(*actual, desired) {
		t.Fatal("forward target drift ignored")
	}
}

func int32Pointer(value int32) *int32 { return &value }
