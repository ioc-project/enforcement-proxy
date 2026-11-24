// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi

import (
	"fmt"
	"reflect"
	"sort"

	corev1 "k8s.io/api/core/v1"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
)

func boolPointer(v bool) *bool { return &v }

func Projection(name, host string) (corev1.Volume, corev1.VolumeMount) {
	mode := int32(0440)
	return corev1.Volume{Name: "shadi-cred-" + common.Hash([]byte(host))[:10], VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{Secret: &corev1.SecretProjection{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}}}}}, corev1.VolumeMount{Name: "shadi-cred-" + common.Hash([]byte(host))[:10], MountPath: "/credentials", ReadOnly: true}
}

func ContainerSecurity() *corev1.SecurityContext {
	uid := int64(65532)
	return &corev1.SecurityContext{RunAsNonRoot: boolPointer(true), RunAsUser: &uid, RunAsGroup: &uid, AllowPrivilegeEscalation: boolPointer(false), ReadOnlyRootFilesystem: boolPointer(true), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
}

func SetEnvironment(container *corev1.Container, values map[string]string) {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		next := corev1.EnvVar{Name: key, Value: values[key]}
		found := false
		for i, env := range container.Env {
			if env.Name == key {
				container.Env[i] = next
				found = true
			}
		}
		if !found {
			container.Env = append(container.Env, next)
		}
	}
}

func AddVolume(pod *corev1.PodSpec, volume corev1.Volume) error {
	for _, old := range pod.Volumes {
		if old.Name == volume.Name {
			if !reflect.DeepEqual(old, volume) {
				return fmt.Errorf("protected SHADi volume collision")
			}
			return nil
		}
	}
	pod.Volumes = append(pod.Volumes, volume)
	return nil
}

func APIVolumes() []corev1.Volume {
	expiration := int64(600)
	mode := int32(0440)
	return []corev1.Volume{{Name: "ioc-api", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token", ExpirationSeconds: &expiration}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "kube-root-ca.crt"}, Items: []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}}}}}}}, {Name: "ioc-pod", VolumeSource: corev1.VolumeSource{DownwardAPI: &corev1.DownwardAPIVolumeSource{DefaultMode: &mode, Items: []corev1.DownwardAPIVolumeFile{{Path: "uid", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.uid"}}}}}}}
}
