// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package nodeguard

import (
	"context"
	"fmt"
	corev1 "k8s.io/api/core/v1"
	"os"
	"reflect"
	"time"
)

const HelperName = "ioc-node-guard"
const ToolsVolume = "ioc-guard-tools"
const ControlVolume = "ioc-guard-control"
const ToolsMount = "/etc/sidecar/guard-tools"
const ControlMount = "/etc/sidecar/guard-control"

func Transport(image, public string) (corev1.Container, corev1.Container, []corev1.Volume, error) {
	helper, _, err := Startup(image, public, "envoy")
	if err != nil {
		return helper, helper, nil, err
	}
	helper.Env = append(helper.Env, corev1.EnvVar{Name: "XTABLES_LOCKFILE", Value: ControlMount + "/xtables.lock"})
	helper.Name = HelperName
	helper.Command = []string{"/usr/local/bin/ioc-node-guard", "serve"}
	root, no := int64(0), false
	helper.SecurityContext.RunAsUser = &root
	helper.SecurityContext.RunAsGroup = &root
	helper.SecurityContext.RunAsNonRoot = &no
	helper.SecurityContext.Capabilities.Add = []corev1.Capability{"NET_ADMIN"}
	helper.VolumeMounts = append(helper.VolumeMounts, corev1.VolumeMount{Name: ControlVolume, MountPath: ControlMount})
	helper.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/usr/local/bin/ioc-node-guard", "status"}}}, PeriodSeconds: 1, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3}
	install := helper.DeepCopy()
	install.Name = "ioc-node-guard-install"
	install.Command = []string{"/bin/cp", "/usr/local/bin/ioc-node-guard", ToolsMount + "/ioc-node-guard"}
	install.Env = nil
	install.ReadinessProbe = nil
	install.SecurityContext.Capabilities.Add = nil
	install.VolumeMounts = []corev1.VolumeMount{{Name: ToolsVolume, MountPath: ToolsMount}}
	volumes := []corev1.Volume{{Name: ToolsVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}, {Name: ControlVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}
	return helper, *install, volumes, nil
}

func ValidateTransport(pod corev1.Pod, image, public string) error {
	helper, install, volumes, err := Transport(image, public)
	if err != nil {
		return err
	}
	found := false
	for _, c := range pod.Spec.Containers {
		if c.Name == HelperName {
			// Compare executable, capabilities and private mounts using the same exact
			// representation as Startup; API default fields are set in the constructor.
			if !sameContainer(c, helper) {
				return fmt.Errorf("unqualified kernel guard helper")
			}
			found = true
		} else if c.Name != "istio-proxy" {
			for _, m := range c.VolumeMounts {
				if m.Name == ToolsVolume || m.Name == ControlVolume {
					return fmt.Errorf("application mounts guard control state")
				}
			}
		}
	}
	if !found {
		return fmt.Errorf("kernel guard helper missing")
	}
	found = false
	for _, c := range pod.Spec.InitContainers {
		if c.Name == install.Name {
			if !sameContainer(c, install) {
				return fmt.Errorf("unqualified guard installer")
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("guard installer missing")
	}
	for _, want := range volumes {
		found = false
		for _, v := range pod.Spec.Volumes {
			if v.Name == want.Name {
				if v.EmptyDir == nil {
					return fmt.Errorf("guard volumes must be private emptyDir")
				}
				found = true
			}
		}
		if !found {
			return fmt.Errorf("guard private volume missing")
		}
	}
	return nil
}

func TransportReady() error {
	body, err := os.ReadFile(ControlMount + "/ready")
	if err != nil || string(body) != "ready" {
		return fmt.Errorf("protected proxy instance is not released")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return (Kernel{}).GateOpen(ctx)
}

func sameContainer(a, b corev1.Container) bool { return reflect.DeepEqual(a, b) }
