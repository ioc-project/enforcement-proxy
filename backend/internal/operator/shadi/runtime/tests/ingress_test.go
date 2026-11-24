// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"reflect"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi/ingress"
	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
	corev1 "k8s.io/api/core/v1"
)

func TestPublicIngressTemplatePreservesAPIDefaultsOnReconcile(t *testing.T) {
	_, ids, plan, _, deps, images := optest.SHADiFixture(t)
	var member reconciler.WorkloadIdentity
	for _, id := range ids.Workloads {
		if id.Kind == reconciler.AgentResource {
			member = id
		}
	}

	plan.SHADi.PublicIngress = map[string]bool{"agent": true}
	template, err := shadiruntime.Template(deps["agent"], member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	var probe *corev1.HTTPGetAction
	for _, container := range template.Spec.Template.Spec.Containers {
		if len(container.Command) == 2 && container.Command[1] == "--ingress" {
			probe = container.ReadinessProbe.HTTPGet
		}
	}
	if probe == nil || probe.Path != "/ready" || probe.Port.IntValue() != ingress.Port {
		t.Fatal("readiness probe must use the trusted ingress listener")
	}
	// The API server persists HTTP as the default scheme for HTTP probes.
	probe.Scheme = corev1.URISchemeHTTP
	next, err := shadiruntime.Template(template, member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(template.Spec.Template, next.Spec.Template) {
		t.Fatal("the reconciler changed the server-defaulted pod template")
	}
}
