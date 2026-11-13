// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// DeploymentSpecMatches accepts documented Kubernetes defaults without weakening
// comparison of admission-added containers, credentials or execution surfaces.
func DeploymentSpecMatches(actual, desired appsv1.DeploymentSpec) bool {
	a, b := actual.DeepCopy(), desired.DeepCopy()
	deploymentDefaults(a)
	deploymentDefaults(b)
	return equality.Semantic.DeepEqual(a, b)
}

func deploymentDefaults(spec *appsv1.DeploymentSpec) {
	if spec.Replicas == nil {
		one := int32(1)
		spec.Replicas = &one
	}
	if spec.RevisionHistoryLimit == nil {
		value := int32(10)
		spec.RevisionHistoryLimit = &value
	}
	if spec.ProgressDeadlineSeconds == nil {
		value := int32(600)
		spec.ProgressDeadlineSeconds = &value
	}
	if spec.Strategy.Type == "" {
		spec.Strategy.Type = appsv1.RollingUpdateDeploymentStrategyType
	}
	if spec.Strategy.Type == appsv1.RollingUpdateDeploymentStrategyType {
		if spec.Strategy.RollingUpdate == nil {
			spec.Strategy.RollingUpdate = &appsv1.RollingUpdateDeployment{}
		}
		if spec.Strategy.RollingUpdate.MaxSurge == nil {
			value := intstr.FromString("25%")
			spec.Strategy.RollingUpdate.MaxSurge = &value
		}
		if spec.Strategy.RollingUpdate.MaxUnavailable == nil {
			value := intstr.FromString("25%")
			spec.Strategy.RollingUpdate.MaxUnavailable = &value
		}
	}
	pod := &spec.Template.Spec
	if pod.DeprecatedServiceAccount == "" {
		pod.DeprecatedServiceAccount = pod.ServiceAccountName
	}
	if pod.RestartPolicy == "" {
		pod.RestartPolicy = corev1.RestartPolicyAlways
	}
	if pod.DNSPolicy == "" {
		pod.DNSPolicy = corev1.DNSClusterFirst
	}
	if pod.SchedulerName == "" {
		pod.SchedulerName = corev1.DefaultSchedulerName
	}
	if pod.TerminationGracePeriodSeconds == nil {
		value := int64(30)
		pod.TerminationGracePeriodSeconds = &value
	}
	if pod.EnableServiceLinks == nil {
		value := true
		pod.EnableServiceLinks = &value
	}
	if pod.PreemptionPolicy == nil {
		value := corev1.PreemptLowerPriority
		pod.PreemptionPolicy = &value
	}
	for i := range pod.Containers {
		containerDefaults(&pod.Containers[i])
	}
	for i := range pod.InitContainers {
		containerDefaults(&pod.InitContainers[i])
	}
	for i := range pod.Volumes {
		volume := &pod.Volumes[i]
		mode := int32(0644)
		if volume.Secret != nil && volume.Secret.DefaultMode == nil {
			volume.Secret.DefaultMode = &mode
		}
		if volume.ConfigMap != nil && volume.ConfigMap.DefaultMode == nil {
			volume.ConfigMap.DefaultMode = &mode
		}
		if volume.DownwardAPI != nil && volume.DownwardAPI.DefaultMode == nil {
			volume.DownwardAPI.DefaultMode = &mode
		}
		if volume.Projected != nil && volume.Projected.DefaultMode == nil {
			volume.Projected.DefaultMode = &mode
		}
	}
}

func containerDefaults(container *corev1.Container) {
	if container.TerminationMessagePath == "" {
		container.TerminationMessagePath = corev1.TerminationMessagePathDefault
	}
	if container.TerminationMessagePolicy == "" {
		container.TerminationMessagePolicy = corev1.TerminationMessageReadFile
	}
	for i := range container.Ports {
		if container.Ports[i].Protocol == "" {
			container.Ports[i].Protocol = corev1.ProtocolTCP
		}
	}
	for _, probe := range []*corev1.Probe{container.ReadinessProbe, container.LivenessProbe, container.StartupProbe} {
		if probe == nil {
			continue
		}
		if probe.TimeoutSeconds == 0 {
			probe.TimeoutSeconds = 1
		}
		if probe.PeriodSeconds == 0 {
			probe.PeriodSeconds = 10
		}
		if probe.SuccessThreshold == 0 {
			probe.SuccessThreshold = 1
		}
		if probe.FailureThreshold == 0 {
			probe.FailureThreshold = 3
		}
		if probe.HTTPGet != nil {
			if probe.HTTPGet.Path == "" {
				probe.HTTPGet.Path = "/"
			}
			if probe.HTTPGet.Scheme == "" {
				probe.HTTPGet.Scheme = corev1.URISchemeHTTP
			}
		}
	}
}

// ServiceSpecMatches compares generated routing fields, preserving API-allocated
// addresses. TCP is the documented default for each port.
func ServiceSpecMatches(actual, desired corev1.ServiceSpec) bool {
	a, b := actual.DeepCopy(), desired.DeepCopy()
	for i := range a.Ports {
		if a.Ports[i].Protocol == "" {
			a.Ports[i].Protocol = corev1.ProtocolTCP
		}
	}
	for i := range b.Ports {
		if b.Ports[i].Protocol == "" {
			b.Ports[i].Protocol = corev1.ProtocolTCP
		}
	}
	return equality.Semantic.DeepEqual(a.Selector, b.Selector) && equality.Semantic.DeepEqual(a.Ports, b.Ports)
}
