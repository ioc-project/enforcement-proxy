// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package contract

import (
	"fmt"
	"reflect"

	corev1 "k8s.io/api/core/v1"
)

func OwnedVolume(previous []corev1.Volume, value corev1.Volume) bool {
	for _, v := range previous {
		if v.Name == value.Name {
			// Kubernetes defaults an omitted downward-API mode to 0644. Accept
			// exactly that default for ledgers from the initial implementation.
			if v.DownwardAPI != nil && v.DownwardAPI.DefaultMode == nil {
				v = *v.DeepCopy()
				mode := int32(0644)
				v.DownwardAPI.DefaultMode = &mode
			}
			if value.DownwardAPI != nil && value.DownwardAPI.DefaultMode == nil {
				value = *value.DeepCopy()
				mode := int32(0644)
				value.DownwardAPI.DefaultMode = &mode
			}
			return reflect.DeepEqual(v, value)
		}
	}
	return false
}

func IdentityVolume() corev1.Volume {
	return corev1.Volume{Name: "ioc-pod", VolumeSource: corev1.VolumeSource{DownwardAPI: &corev1.DownwardAPIVolumeSource{Items: []corev1.DownwardAPIVolumeFile{{Path: "hash", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.annotations['ioc.cisco.com/configuration-hash']"}}, {Path: "uid", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.uid"}}, {Path: "namespace", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.namespace"}}}}}}
}

// The qualified mesh injects the proxy into Pods, never the owner's Deployment
// template. An owner-defined proxy can merge arbitrary execution hooks into that
// privileged transport role even while retaining the qualified image and filters.
func ValidateProxyInjectionOwner(spec corev1.PodSpec) error {
	for _, containers := range [][]corev1.Container{spec.Containers, spec.InitContainers} {
		for _, container := range containers {
			if container.Name == "istio-proxy" {
				return fmt.Errorf("native proxy must be supplied by qualified mesh injection")
			}
		}
	}
	return nil
}

const UserVolume = "sidecar.istio.io/userVolume"

const UserMount = "sidecar.istio.io/userVolumeMount"

const ProxyConfigAnnotation = "proxy.istio.io/config"

type MCPLoopback struct {
	GuardImage   string `json:"guard_image"`
	ListenerPort int    `json:"listener_port"`
	BackendPort  int    `json:"backend_port"`
}

const LocalOriginLua = `function envoy_on_request(h)
 h:streamInfo():dynamicMetadata():set("ioc.local_origin", "direct_remote", h:streamInfo():downstreamDirectRemoteAddress())
end`
