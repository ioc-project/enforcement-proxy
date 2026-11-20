// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"reflect"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func (r *Runtime) Qualify(ctx context.Context, binding string, plan reconciler.HTTPPlan, deps map[string]*appsv1.Deployment, verifier *appsv1.Deployment) (map[string][]string, bool, error) {
	grant := map[string][]string{}
	owners := map[string]string{}
	expected := map[string]*appsv1.Deployment{}
	for name := range deps {
		dep := &appsv1.Deployment{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: verifier.Namespace, Name: name}, dep); err != nil {
			return nil, false, err
		}
		if !shadiadapter.MatchingTemplate(dep.Spec.Template, deps[name].Spec.Template) {
			return nil, false, nil
		}
		expected[name] = dep
	}
	actualVerifier := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(verifier), actualVerifier); err != nil {
		return nil, false, err
	}
	if !shadiadapter.MatchingTemplate(actualVerifier.Spec.Template, verifier.Spec.Template) {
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
			if pod.UID == "" || pod.Annotations[kube.HashAnnotation] != plan.Generation || pod.Labels[kube.OwnerLabel] != binding || kube.ValidatePodOwner(ctx, r, pod, dep) != nil {
				return nil, false, nil
			}
			if dep.Name != actualVerifier.Name {
				public, image := "", ""
				for _, init := range dep.Spec.Template.Spec.InitContainers {
					if init.Name == nodeguard.InitName {
						image = init.Image
						for _, env := range init.Env {
							if env.Name == "IOC_NODE_GUARD_PUBLIC_KEY" {
								public = env.Value
							}
						}
					}
				}
				if nodeguard.ValidateStartup(pod, image, public, "shadi-ipc") != nil || nodeguard.ValidateReceipt(pod, public, "shadi-ipc") != nil {
					return nil, false, nil
				}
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
				isTrusted := container.Name == "verifier" || plan.SHADi.PublicIngress[dep.Name] && container.Name == publicIngressName || trustedProvider(plan, dep.Name, container.Name) || plan.SHADi.Telemetry[dep.Name] && container.Name == telemetryName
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
				} else if !reflect.DeepEqual(actual.SecurityContext, container.SecurityContext) || !shadiadapter.MatchingExecution(*actual, container) {
					return nil, false, nil
				}
			}
			if len(pod.Spec.InitContainers) != len(dep.Spec.Template.Spec.InitContainers) {
				return nil, false, nil
			}
			for i, init := range dep.Spec.Template.Spec.InitContainers {
				if !shadiadapter.EqualInit(pod.Spec.InitContainers[i], init) {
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
			if envoyadapter.ValidateApprovedIPs(ips, pod.Status.PodIPs) != nil {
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
		if service.Labels[kube.OwnerLabel] != binding || !reflect.DeepEqual(service.Spec.Selector, expected[expectedOwner].Spec.Selector.MatchLabels) || len(service.Spec.Ports) != 1 || int(service.Spec.Ports[0].Port) != expectedPort || service.Spec.Ports[0].TargetPort.IntVal != int32(expectedPort) {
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
