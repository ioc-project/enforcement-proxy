// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi

import (
	"reflect"

	corev1 "k8s.io/api/core/v1"
)

const hashAnnotation = "ioc.cisco.com/configuration-hash"

const shadiContainersAnnotation = "ioc.cisco.com/shadi-containers"

// Compare applied protected configuration with the candidate, not merely with
// whatever a cached Deployment currently happens to contain.
func MatchingTemplate(actual, wanted corev1.PodTemplateSpec) bool {
	for _, key := range []string{hashAnnotation, "ioc.cisco.com/shadi-physical-registry", shadiContainersAnnotation} {
		if actual.Annotations[key] != wanted.Annotations[key] {
			return false
		}
	}
	a, b := actual.Spec, wanted.Spec
	if a.ServiceAccountName != b.ServiceAccountName || a.AutomountServiceAccountToken == nil || *a.AutomountServiceAccountToken || !reflect.DeepEqual(a.Volumes, b.Volumes) || len(a.Containers) != len(b.Containers) || len(a.InitContainers) != len(b.InitContainers) {
		return false
	}
	for i, container := range b.Containers {
		candidate := a.Containers[i]
		if candidate.Name != container.Name || candidate.Image != container.Image || !reflect.DeepEqual(candidate.Env, container.Env) || !reflect.DeepEqual(candidate.VolumeMounts, container.VolumeMounts) || !reflect.DeepEqual(candidate.SecurityContext, container.SecurityContext) || !MatchingExecution(candidate, container) {
			return false
		}
	}
	for i, container := range b.InitContainers {
		if !EqualInit(a.InitContainers[i], container) {
			return false
		}
	}
	return true
}

// Execution may be rewritten by Pod admission independently of the Deployment.
// Compare every additional code-execution surface against the protected template;
// normalize only documented probe defaults applied by the Kubernetes API.
func MatchingExecution(actual, expected corev1.Container) bool {
	return reflect.DeepEqual(actual.Command, expected.Command) && reflect.DeepEqual(actual.Args, expected.Args) &&
		reflect.DeepEqual(actual.EnvFrom, expected.EnvFrom) && actual.WorkingDir == expected.WorkingDir &&
		reflect.DeepEqual(actual.VolumeDevices, expected.VolumeDevices) && reflect.DeepEqual(actual.RestartPolicy, expected.RestartPolicy) &&
		reflect.DeepEqual(actual.Lifecycle, expected.Lifecycle) &&
		reflect.DeepEqual(normalizedSHADiProbe(actual.StartupProbe), normalizedSHADiProbe(expected.StartupProbe)) &&
		reflect.DeepEqual(normalizedSHADiProbe(actual.LivenessProbe), normalizedSHADiProbe(expected.LivenessProbe)) &&
		reflect.DeepEqual(normalizedSHADiProbe(actual.ReadinessProbe), normalizedSHADiProbe(expected.ReadinessProbe))
}

func normalizedSHADiProbe(value *corev1.Probe) *corev1.Probe {
	if value == nil {
		return nil
	}
	next := value.DeepCopy()
	if next.TimeoutSeconds == 0 {
		next.TimeoutSeconds = 1
	}
	if next.PeriodSeconds == 0 {
		next.PeriodSeconds = 10
	}
	if next.SuccessThreshold == 0 {
		next.SuccessThreshold = 1
	}
	if next.FailureThreshold == 0 {
		next.FailureThreshold = 3
	}
	if next.HTTPGet != nil {
		if next.HTTPGet.Path == "" {
			next.HTTPGet.Path = "/"
		}
		if next.HTTPGet.Scheme == "" {
			next.HTTPGet.Scheme = corev1.URISchemeHTTP
		}
	}
	return next
}
