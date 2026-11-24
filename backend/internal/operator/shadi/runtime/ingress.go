// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"fmt"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/ingress"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	publicIngressName = "ioc-shadi-ingress"
	publicIngressPort = ingress.Port
)

func addPublicIngress(pod *corev1.PodSpec, workload string, plan reconciler.HTTPPlan, images map[string]string, owned map[string]bool) error {
	if !plan.SHADi.PublicIngress[workload] {
		return nil
	}
	for _, container := range pod.Containers {
		if container.Name == publicIngressName {
			return fmt.Errorf("SHADi public ingress container name already used")
		}
	}
	image := images["SHADI_VERIFIER_IMAGE"]
	if !common.DigestImage.MatchString(image) {
		return fmt.Errorf("SHADi public ingress requires a digest-pinned verifier image")
	}
	pod.Containers = append(pod.Containers, corev1.Container{
		Name: publicIngressName, Image: image, ImagePullPolicy: corev1.PullIfNotPresent,
		Command: []string{"/ioc-shadi-verifier", "--ingress"}, SecurityContext: shadiadapter.ContainerSecurity(),
		TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile,
		Ports: []corev1.ContainerPort{{Name: "shadi-http", ContainerPort: publicIngressPort, Protocol: corev1.ProtocolTCP}},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:  corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/ready", Port: intstr.FromInt(publicIngressPort), Scheme: corev1.URISchemeHTTP}},
			PeriodSeconds: 3, TimeoutSeconds: 2, SuccessThreshold: 1, FailureThreshold: 3,
		},
	})
	owned[publicIngressName] = true
	return nil
}
