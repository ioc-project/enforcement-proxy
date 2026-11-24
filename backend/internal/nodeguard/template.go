// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"reflect"
	"regexp"

	corev1 "k8s.io/api/core/v1"
)

const InitName = "ioc-node-guard-wait"
const VolumeName = "ioc-node-guard"

func ValidateConfig(image, public string) error {
	if !regexp.MustCompile(`^[^\s@]+@sha256:[a-f0-9]{64}$`).MatchString(image) {
		return fmt.Errorf("immutable node guard image required")
	}
	key, err := base64.StdEncoding.DecodeString(public)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return fmt.Errorf("node guard public key required")
	}
	return nil
}

func Startup(image, public, mode string) (corev1.Container, corev1.Volume, error) {
	if err := ValidateConfig(image, public); err != nil {
		return corev1.Container{}, corev1.Volume{}, err
	}
	if mode != "envoy" && mode != "shadi-ipc" {
		return corev1.Container{}, corev1.Volume{}, fmt.Errorf("invalid guard startup mode")
	}
	yes, no, uid := true, false, int64(65534)
	c := corev1.Container{Name: InitName, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{"/usr/local/bin/ioc-node-guard", "wait"}, SecurityContext: &corev1.SecurityContext{RunAsUser: &uid, RunAsGroup: &uid, RunAsNonRoot: &yes, ReadOnlyRootFilesystem: &yes, AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}}, VolumeMounts: []corev1.VolumeMount{{Name: VolumeName, MountPath: "/run/ioc-node-guard", ReadOnly: true}}, TerminationMessagePath: corev1.TerminationMessagePathDefault, TerminationMessagePolicy: corev1.TerminationMessageReadFile}
	c.Env = []corev1.EnvVar{{Name: "IOC_NODE_GUARD_PUBLIC_KEY", Value: public}, {Name: "IOC_NODE_GUARD_MODE", Value: mode}}
	for _, field := range []struct{ name, path string }{{"POD_UID", "metadata.uid"}, {"POD_NAMESPACE", "metadata.namespace"}, {"POD_NODE", "spec.nodeName"}, {"POD_GENERATION", "metadata.annotations['" + GenerationAnnotation + "']"}} {
		c.Env = append(c.Env, corev1.EnvVar{Name: field.name, ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: field.path}}})
	}
	fileMode := int32(0644)
	v := corev1.Volume{Name: VolumeName, VolumeSource: corev1.VolumeSource{DownwardAPI: &corev1.DownwardAPIVolumeSource{DefaultMode: &fileMode, Items: []corev1.DownwardAPIVolumeFile{{Path: "receipt", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.annotations['" + ReceiptAnnotation + "']"}}}}}}
	return c, v, nil
}

// ValidateStartup checks the real admitted init, including all environment,
// execution, credential mounts and volume projections. A label is insufficient.
func ValidateStartup(pod corev1.Pod, image, public, mode string) error {
	want, volume, err := Startup(image, public, mode)
	if err != nil {
		return err
	}
	found := false
	for index, init := range pod.Spec.InitContainers {
		if !found && init.Name != InitName && init.Name != "istio-validation" {
			return fmt.Errorf("untrusted init precedes node barrier at index %d", index)
		}
		if init.Name == InitName {
			if found || !reflect.DeepEqual(init, want) {
				return fmt.Errorf("unqualified node startup barrier")
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("node startup barrier missing")
	}
	found = false
	for _, v := range pod.Spec.Volumes {
		if v.Name == VolumeName {
			if found || !reflect.DeepEqual(v, volume) {
				return fmt.Errorf("node receipt projection differs")
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("node receipt projection missing")
	}
	if pod.Annotations[ModeAnnotation] != mode {
		return fmt.Errorf("node containment mode differs")
	}
	return nil
}
func ValidateReceipt(pod corev1.Pod, public, mode string) error {
	key, err := base64.StdEncoding.DecodeString(public)
	if err != nil {
		return err
	}
	r, err := Decode(pod.Annotations[ReceiptAnnotation], key)
	if err != nil {
		return err
	}
	if r.PodUID != string(pod.UID) || r.Namespace != pod.Namespace || r.Node != pod.Spec.NodeName || r.Generation != pod.Annotations[GenerationAnnotation] || r.Policy.Mode != mode {
		return fmt.Errorf("node containment receipt belongs to another physical generation")
	}
	return nil
}
