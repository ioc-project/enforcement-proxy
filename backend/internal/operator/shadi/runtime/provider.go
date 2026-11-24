// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"fmt"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	corev1 "k8s.io/api/core/v1"
)

func providerName(workload string) string {
	return "ioc-provider-" + common.Hash([]byte(workload))[:12]
}

func addProvider(pod *corev1.PodSpec, workload string, plan reconciler.HTTPPlan, runtime map[string]string, owned map[string]bool) error {
	if _, ok := plan.SHADi.Providers[workload]; !ok {
		return nil
	}
	if !common.DigestImage.MatchString(runtime["SHADI_VERIFIER_IMAGE"]) {
		return fmt.Errorf("provider requires a digest-pinned verifier image")
	}
	host := plan.SHADi.ProviderHosts[workload]
	if h, ok := plan.SHADi.Hosts[host]; !ok || h.Workload != workload {
		return fmt.Errorf("provider credential owner missing")
	}
	name := providerName(workload)
	for _, c := range pod.Containers {
		if c.Name == name {
			return fmt.Errorf("provider container collision")
		}
	}
	volume := corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}
	if err := shadiadapter.AddVolume(pod, volume); err != nil {
		return err
	}
	for i := range pod.Containers {
		if owned[pod.Containers[i].Name] {
			continue
		}
		mounts := pod.Containers[i].VolumeMounts[:0]
		for _, m := range pod.Containers[i].VolumeMounts {
			if m.MountPath == "/run/provider" {
				if m.Name != name || !m.ReadOnly {
					return fmt.Errorf("provider IPC mount collision")
				}
				continue
			}
			mounts = append(mounts, m)
		}
		pod.Containers[i].VolumeMounts = append(mounts, corev1.VolumeMount{Name: name, MountPath: "/run/provider", ReadOnly: true})
	}
	_, credential := shadiadapter.Projection("", host)
	container := corev1.Container{Name: name, Image: runtime["SHADI_VERIFIER_IMAGE"], ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{"/ioc-shadi-verifier", "--provider"}, SecurityContext: shadiadapter.ContainerSecurity(), TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile, VolumeMounts: []corev1.VolumeMount{credential, {Name: name, MountPath: "/run/provider"}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}, {Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}}}
	env := map[string]string{"ENFORCEMENT_FAILURE_POSTURE": "fail_closed"}
	for k, v := range runtime {
		if strings.HasPrefix(k, "CF_ENFORCEMENT_") || strings.HasPrefix(k, "AUDIT_") || k == "MAX_MEDIATED_BODY_BYTES" || k == "LOG_FORMAT" || k == "LOG_LEVEL" {
			env[k] = v
		}
	}
	shadiadapter.SetEnvironment(&container, env)
	container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/ioc-shadi-verifier", "--provider-healthcheck"}}}, PeriodSeconds: 2, TimeoutSeconds: 2, SuccessThreshold: 1, FailureThreshold: 3}
	pod.Containers = append(pod.Containers, container)
	owned[name] = true
	return nil
}

func trustedProvider(plan reconciler.HTTPPlan, workload, name string) bool {
	_, ok := plan.SHADi.Providers[workload]
	return ok && name == providerName(workload)
}
