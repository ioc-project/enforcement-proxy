// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"fmt"
	"path"
	"slices"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/telemetry"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	corev1 "k8s.io/api/core/v1"
)

const telemetryName = "ioc-shadi-telemetry"
const telemetrySocketEnv = "IOC_SHADI_TELEMETRY_SOCKET"

// telemetryEnabled is an opt-in to the cluster-local collector declared by the
// workload. Arbitrary telemetry targets are not granted a trusted network path.
func telemetryEnabled(container corev1.Container) bool {
	for _, entry := range container.Env {
		if entry.Name == "OTLP_HTTP_ENDPOINT" {
			return entry.ValueFrom == nil && entry.Value == telemetry.Collector
		}
	}
	return false
}

// clearTelemetry retires only the operator-owned relay's mounting contract.
func clearTelemetry(pod *corev1.PodSpec) {
	pod.Volumes = slices.DeleteFunc(pod.Volumes, func(volume corev1.Volume) bool { return volume.Name == telemetryName })
	for i := range pod.Containers {
		app := &pod.Containers[i]
		app.VolumeMounts = slices.DeleteFunc(app.VolumeMounts, func(mount corev1.VolumeMount) bool {
			return mount.Name == telemetryName && mount.MountPath == path.Dir(telemetry.Socket)
		})
		app.Env = slices.DeleteFunc(app.Env, func(entry corev1.EnvVar) bool { return entry.Name == telemetrySocketEnv })
	}
}

func addTelemetry(pod *corev1.PodSpec, runtime map[string]string, owned map[string]bool) error {
	apps := []*corev1.Container{}
	for i := range pod.Containers {
		container := &pod.Containers[i]
		if container.Name == telemetryName {
			return fmt.Errorf("telemetry container collision")
		}
		if !owned[container.Name] && telemetryEnabled(*container) {
			apps = append(apps, container)
		}
	}
	if len(apps) == 0 {
		return fmt.Errorf("telemetry requires the literal cluster-local OTLP endpoint on an application")
	}
	image := runtime["SHADI_VERIFIER_IMAGE"]
	if !common.DigestImage.MatchString(image) {
		return fmt.Errorf("telemetry requires a digest-pinned verifier image")
	}
	volume := corev1.Volume{Name: telemetryName, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}
	if err := shadiadapter.AddVolume(pod, volume); err != nil {
		return err
	}
	directory := path.Dir(telemetry.Socket)
	for _, app := range apps {
		found := false
		for _, mount := range app.VolumeMounts {
			if mount.Name != telemetryName && mount.MountPath != directory {
				continue
			}
			if found || mount.Name != telemetryName || mount.MountPath != directory || !mount.ReadOnly || mount.SubPath != "" || mount.SubPathExpr != "" {
				return fmt.Errorf("telemetry IPC mount collision")
			}
			found = true
		}
		if !found {
			app.VolumeMounts = append(app.VolumeMounts, corev1.VolumeMount{Name: telemetryName, MountPath: directory, ReadOnly: true})
		}
		shadiadapter.SetEnvironment(app, map[string]string{telemetrySocketEnv: telemetry.Socket})
	}
	relay := corev1.Container{
		Name: telemetryName, Image: image, ImagePullPolicy: corev1.PullIfNotPresent,
		Command: []string{"/ioc-shadi-verifier", "--telemetry"}, SecurityContext: shadiadapter.ContainerSecurity(),
		TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile,
		VolumeMounts:   []corev1.VolumeMount{{Name: telemetryName, MountPath: directory}},
		ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/ioc-shadi-verifier", "--telemetry-healthcheck"}}}, PeriodSeconds: 2, TimeoutSeconds: 2, SuccessThreshold: 1, FailureThreshold: 3},
	}
	pod.Containers = append(pod.Containers, relay)
	owned[telemetryName] = true
	return nil
}
