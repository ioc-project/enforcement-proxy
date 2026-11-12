// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package status

import (
	"context"
	"errors"
	"reflect"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	record "k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
)

type Reporter struct {
	client.Client
	Recorder record.EventRecorder
}

// Reason values are fixed controller constants; tenant identifiers are never
// metric labels. Detailed workload context remains in conditions and Events.
var failures = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "ioc_operator_reconciliation_failures_total", Help: "Failed workload reconciliation attempts by fixed prerequisite reason."}, []string{"reason"})

func (r *Reporter) Fail(ctx context.Context, b *unstructured.Unstructured, reason string, diagnostics ...error) error {
	message := reason
	for _, err := range diagnostics {
		var safe common.DiagnosticError
		if errors.As(err, &safe) {
			message += ": " + safe.Error()
		}
	}
	failures.WithLabelValues(reason).Inc()
	if r.Recorder != nil && kube.Condition(b, "Qualified") != "False" {
		r.Recorder.Event(b, corev1.EventTypeWarning, reason, "Workload mediation is not qualified: "+message)
	}
	return r.StatusWithMessage(ctx, b, map[string]bool{"ProfileResolved": false, "DeploymentPatched": false, "ProxyReady": false, "AuditCFNReachable": false, "Qualified": false}, reason, message)
}

func (r *Reporter) Conditions(ctx context.Context, b *unstructured.Unstructured, values map[string]bool, reason string, observations ...metav1.Condition) error {
	return r.StatusWithMessage(ctx, b, values, reason, reason, observations...)
}

func (r *Reporter) StatusWithMessage(ctx context.Context, b *unstructured.Unstructured, values map[string]bool, reason, message string, observations ...metav1.Condition) error {
	before := b.DeepCopy()
	if b.Object["status"] == nil {
		b.Object["status"] = map[string]interface{}{}
	}
	var conditions []metav1.Condition
	raw, _, _ := unstructured.NestedSlice(b.Object, "status", "conditions")
	for _, value := range raw {
		if m, ok := value.(map[string]interface{}); ok {
			var c metav1.Condition
			if runtime.DefaultUnstructuredConverter.FromUnstructured(m, &c) == nil {
				conditions = append(conditions, c)
			}
		}
	}
	for kind, value := range values {
		state := metav1.ConditionFalse
		if value {
			state = metav1.ConditionTrue
		}
		meta.SetStatusCondition(&conditions, metav1.Condition{Type: kind, Status: state, Reason: reason, Message: message, ObservedGeneration: b.GetGeneration()})
	}
	// Explicit observations can report Unknown without asserting a failed probe.
	for _, observation := range observations {
		observation.ObservedGeneration = b.GetGeneration()
		meta.SetStatusCondition(&conditions, observation)
	}
	output := []interface{}{}
	for _, c := range conditions {
		m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&c)
		if err != nil {
			return err
		}
		output = append(output, m)
	}
	_ = unstructured.SetNestedSlice(b.Object, output, "status", "conditions")
	_ = unstructured.SetNestedField(b.Object, b.GetGeneration(), "status", "observedGeneration")
	if reflect.DeepEqual(before.Object, b.Object) {
		return nil
	}
	return r.Status().Patch(ctx, b, client.MergeFrom(before))
}

func init() { metrics.Registry.MustRegister(failures) }

func Identity(ctx context.Context, r client.Client, source *corev1.ConfigMap, phase, reason string) error {
	if source.Annotations["ioc.cisco.com/phase"] == phase && source.Annotations["ioc.cisco.com/reason"] == reason {
		return nil
	}
	before := source.DeepCopy()
	if source.Annotations == nil {
		source.Annotations = map[string]string{}
	}
	source.Annotations["ioc.cisco.com/phase"] = phase
	source.Annotations["ioc.cisco.com/reason"] = reason
	return r.Patch(ctx, source, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}
