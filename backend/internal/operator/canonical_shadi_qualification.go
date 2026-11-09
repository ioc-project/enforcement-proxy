// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"reflect"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (r *Reconciler) qualifyCanonicalSHADi(ctx context.Context, binding string, plan reconciler.HTTPPlan, deps map[string]*appsv1.Deployment, verifier *appsv1.Deployment) (map[string][]string, bool, error) {
	grant := map[string][]string{}
	owners := map[string]string{}
	expected := map[string]*appsv1.Deployment{}
	for name := range deps {
		dep := &appsv1.Deployment{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: verifier.Namespace, Name: name}, dep); err != nil {
			return nil, false, err
		}
		if !matchingSHADiTemplate(dep.Spec.Template, deps[name].Spec.Template) {
			return nil, false, nil
		}
		expected[name] = dep
	}
	actualVerifier := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(verifier), actualVerifier); err != nil {
		return nil, false, err
	}
	if !matchingSHADiTemplate(actualVerifier.Spec.Template, verifier.Spec.Template) {
		return nil, false, nil
	}
	expected[actualVerifier.Name] = actualVerifier
	for _, dep := range expected {
		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		if desired < 1 || dep.Status.ObservedGeneration < dep.Generation || dep.Status.UpdatedReplicas != desired || dep.Status.ReadyReplicas != desired || dep.Status.AvailableReplicas != desired {
			return nil, false, nil
		}
		pods := &corev1.PodList{}
		if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels(dep.Spec.Selector.MatchLabels)); err != nil {
			return nil, false, err
		}
		qualified := int32(0)
		for _, pod := range pods.Items {
			if pod.DeletionTimestamp != nil {
				continue
			}
			if pod.UID == "" || pod.Annotations[hashAnnotation] != plan.Generation || pod.Labels[ownerLabel] != binding || r.validateLocalPodOwner(ctx, pod, dep) != nil {
				return nil, false, nil
			}
			if pod.Spec.ServiceAccountName != dep.Spec.Template.Spec.ServiceAccountName || pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken || pod.Spec.HostNetwork || pod.Spec.HostPID || pod.Spec.HostIPC || pod.Spec.ShareProcessNamespace != nil && *pod.Spec.ShareProcessNamespace {
				return nil, false, nil
			}
			ready := map[string]bool{}
			for _, status := range pod.Status.ContainerStatuses {
				ready[status.Name] = status.Ready
			}
			if pod.Status.Phase != corev1.PodRunning {
				return nil, false, nil
			}
			if len(pod.Spec.Containers) != len(dep.Spec.Template.Spec.Containers) {
				return nil, false, nil
			}
			for _, container := range dep.Spec.Template.Spec.Containers {
				actual := (*corev1.Container)(nil)
				for i := range pod.Spec.Containers {
					if pod.Spec.Containers[i].Name == container.Name {
						actual = &pod.Spec.Containers[i]
					}
				}
				if actual == nil || !ready[container.Name] || actual.Image != container.Image || !reflect.DeepEqual(actual.Env, container.Env) || !reflect.DeepEqual(actual.VolumeMounts, container.VolumeMounts) {
					return nil, false, nil
				}
				isTrusted := container.Name == "verifier"
				for host := range plan.SHADi.Hosts {
					if host == container.Name {
						isTrusted = true
					}
				}
				if !isTrusted {
					for _, mount := range actual.VolumeMounts {
						if mount.Name == "ioc-api" || strings.HasPrefix(mount.Name, "shadi-cred-") {
							return nil, false, nil
						}
					}
				} else if !reflect.DeepEqual(actual.SecurityContext, container.SecurityContext) || !matchingSHADiExecution(*actual, container) {
					return nil, false, nil
				}
			}
			if len(pod.Spec.InitContainers) != len(dep.Spec.Template.Spec.InitContainers) {
				return nil, false, nil
			}
			for i, init := range dep.Spec.Template.Spec.InitContainers {
				if !equalSHADiInit(pod.Spec.InitContainers[i], init) {
					return nil, false, nil
				}
			}
			if !reflect.DeepEqual(pod.Spec.Volumes, dep.Spec.Template.Spec.Volumes) {
				return nil, false, nil
			}
			ips := []string{}
			for _, ip := range pod.Status.PodIPs {
				ips = append(ips, ip.IP)
			}
			if validateApprovedIPs(ips, pod.Status.PodIPs) != nil {
				return nil, false, nil
			}
			grant[string(pod.UID)] = ips
			owners[string(pod.UID)] = dep.Name
			qualified++
		}
		if qualified != desired {
			return nil, false, nil
		}
	}
	// Verify selected Services point only to qualified Pod UIDs/addresses. A ready
	// Deployment without matching EndpointSlices is not a serving receipt.
	serviceNames := []string{binding + "-verifier"}
	for host, h := range plan.SHADi.Hosts {
		if h.Role != "client" {
			serviceNames = append(serviceNames, host)
		}
	}
	for _, name := range serviceNames {
		expectedOwner := verifier.Name
		expectedPort := 8443
		if host, ok := plan.SHADi.Hosts[name]; ok {
			expectedOwner = host.Workload
			expectedPort = host.ListenPort
		}
		service := &corev1.Service{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: verifier.Namespace, Name: name}, service); err != nil {
			return nil, false, err
		}
		if service.Labels[ownerLabel] != binding || !reflect.DeepEqual(service.Spec.Selector, expected[expectedOwner].Spec.Selector.MatchLabels) || len(service.Spec.Ports) != 1 || int(service.Spec.Ports[0].Port) != expectedPort || service.Spec.Ports[0].TargetPort.IntVal != int32(expectedPort) {
			return nil, false, nil
		}
		slices := &discoveryv1.EndpointSliceList{}
		if err := r.List(ctx, slices, client.InNamespace(verifier.Namespace), client.MatchingLabels{discoveryv1.LabelServiceName: name}); err != nil {
			return nil, false, err
		}
		observed := 0
		for _, slice := range slices.Items {
			for _, endpoint := range slice.Endpoints {
				if endpoint.Conditions.Ready == nil || !*endpoint.Conditions.Ready || endpoint.TargetRef == nil || endpoint.TargetRef.Kind != "Pod" {
					return nil, false, nil
				}
				ips, ok := grant[string(endpoint.TargetRef.UID)]
				if !ok || owners[string(endpoint.TargetRef.UID)] != expectedOwner {
					return nil, false, nil
				}
				for _, ip := range endpoint.Addresses {
					found := false
					for _, actual := range ips {
						if actual == ip {
							found = true
						}
					}
					if !found {
						return nil, false, nil
					}
				}
				observed++
			}
		}
		if observed == 0 {
			return nil, false, nil
		}
	}
	return grant, true, nil
}

// Compare applied protected configuration with the candidate, not merely with
// whatever a cached Deployment currently happens to contain.
func matchingSHADiTemplate(actual, wanted corev1.PodTemplateSpec) bool {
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
		if candidate.Name != container.Name || candidate.Image != container.Image || !reflect.DeepEqual(candidate.Env, container.Env) || !reflect.DeepEqual(candidate.VolumeMounts, container.VolumeMounts) || !reflect.DeepEqual(candidate.SecurityContext, container.SecurityContext) || !matchingSHADiExecution(candidate, container) {
			return false
		}
	}
	for i, container := range b.InitContainers {
		if !equalSHADiInit(a.InitContainers[i], container) {
			return false
		}
	}
	return true
}

// Execution may be rewritten by Pod admission independently of the Deployment.
// Compare every additional code-execution surface against the protected template;
// normalize only documented probe defaults applied by the Kubernetes API.
func matchingSHADiExecution(actual, expected corev1.Container) bool {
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
