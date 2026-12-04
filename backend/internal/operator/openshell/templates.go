// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"sort"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
)

const ownerLabel = "ioc.cisco.com/binding"

const hashAnnotation = "ioc.cisco.com/configuration-hash"

func boolPointer(value bool) *bool { return &value }

func ObjectMeta(b metav1.Object, name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Namespace: b.GetNamespace(), Labels: map[string]string{ownerLabel: b.GetName()}, Annotations: map[string]string{BindingUIDAnnotation: string(b.GetUID())}}
}

func Deployment(b *unstructured.Unstructured, role, image, generation string) *appsv1.Deployment {
	labels := map[string]string{ownerLabel: b.GetName(), "ioc.cisco.com/openshell-role": role}
	one := int32(1)
	group := int64(65532)
	return &appsv1.Deployment{
		ObjectMeta: ObjectMeta(b, b.GetName()+"-"+role),
		Spec: appsv1.DeploymentSpec{
			Replicas: &one,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						hashAnnotation:            generation,
						BindingUIDAnnotation:      string(b.GetUID()),
						"sidecar.istio.io/inject": "false",
					},
				},
				Spec: corev1.PodSpec{
					AutomountServiceAccountToken: boolPointer(false),
					SecurityContext: &corev1.PodSecurityContext{
						FSGroup:        &group,
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					Containers: []corev1.Container{{Name: role, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, SecurityContext: kube.ContainerSecurity()}},
					Volumes: []corev1.Volume{{Name: "tmp", VolumeSource: corev1.VolumeSource{
						EmptyDir: &corev1.EmptyDirVolumeSource{Medium: corev1.StorageMediumMemory},
					}}},
				},
			},
		},
	}
}

func SecretProjection(volume, name string, keys map[string]string) corev1.Volume {
	mode := int32(0440)
	items := []corev1.KeyToPath{}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, key := range sorted {
		items = append(items, corev1.KeyToPath{Key: key, Path: keys[key]})
	}
	return corev1.Volume{Name: volume, VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: name, Items: items, DefaultMode: &mode}}}
}

func ConfigMapVolume(volume, name string) corev1.Volume {
	return corev1.Volume{Name: volume, VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}}
}

func Service(b *unstructured.Unstructured, role string, ports []corev1.ServicePort) *corev1.Service {
	return &corev1.Service{ObjectMeta: ObjectMeta(b, b.GetName()+"-"+role), Spec: corev1.ServiceSpec{Selector: map[string]string{ownerLabel: b.GetName(), "ioc.cisco.com/openshell-role": role}, Ports: ports}}
}
