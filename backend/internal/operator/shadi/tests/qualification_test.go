// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package shadi_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
)

func TestSHADiExecutionAcceptsOnlyAPIProbeDefaults(t *testing.T) {
	expected := corev1.Container{ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Port: intstr.FromInt(8080)}}}}
	actual := expected.DeepCopy()
	actual.ReadinessProbe.TimeoutSeconds = 1
	actual.ReadinessProbe.PeriodSeconds = 10
	actual.ReadinessProbe.SuccessThreshold = 1
	actual.ReadinessProbe.FailureThreshold = 3
	actual.ReadinessProbe.HTTPGet.Path = "/"
	actual.ReadinessProbe.HTTPGet.Scheme = corev1.URISchemeHTTP
	if !shadiadapter.MatchingExecution(*actual, expected) {
		t.Fatal("normal API defaults rejected")
	}
	actual.ReadinessProbe.TimeoutSeconds = 2
	if shadiadapter.MatchingExecution(*actual, expected) {
		t.Fatal("changed execution deadline accepted as default")
	}
}
