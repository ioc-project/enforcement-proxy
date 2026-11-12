// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification

import (
	"context"
	"encoding/json"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
)

type Probe interface {
	Check(context.Context, corev1.Pod, common.Release) (bool, bool, error)
}

type Runtime struct {
	client.Reader
	Config common.Config
	Probe  Probe
}

func (r *Runtime) ValidateSelector(ctx context.Context, dep *appsv1.Deployment) error {
	if dep.Spec.Selector == nil || len(dep.Spec.Selector.MatchLabels) == 0 {
		return fmt.Errorf("empty selector")
	}
	selected, err := metav1.LabelSelectorAsSelector(dep.Spec.Selector)
	if err != nil || !selected.Matches(labels.Set(dep.Spec.Template.Labels)) {
		return fmt.Errorf("invalid deployment selector")
	}
	deployments := &appsv1.DeploymentList{}
	if err := r.List(ctx, deployments, client.InNamespace(dep.Namespace)); err != nil {
		return err
	}
	for _, other := range deployments.Items {
		if other.Name != dep.Name && selected.Matches(labels.Set(other.Spec.Template.Labels)) {
			return fmt.Errorf("deployment selector overlaps another workload")
		}
	}
	return nil
}

func (r *Runtime) CheckSelectors(ctx context.Context, dep *appsv1.Deployment, binding string) error {
	for _, gvk := range install.ResourceGVKs {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := r.List(ctx, list, client.InNamespace(dep.Namespace)); err != nil {
			return err
		}
		for _, object := range list.Items {
			if object.GetLabels()[kube.OwnerLabel] == binding {
				continue
			}
			path := []string{"spec", "selector", "matchLabels"}
			if gvk.Kind == "EnvoyFilter" {
				path = []string{"spec", "workloadSelector", "labels"}
			}
			selector, found, err := unstructured.NestedStringMap(object.Object, path...)
			if err != nil {
				return err
			}
			if !found || len(selector) == 0 {
				return fmt.Errorf("unscoped Istio %s conflicts with adoption", gvk.Kind)
			}
			if labels.SelectorFromSet(selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
				return fmt.Errorf("Istio selector overlap")
			}
		}
	}
	return nil
}

func (r *Runtime) Qualify(ctx context.Context, dep *appsv1.Deployment, binding, cfgHash string) (bool, bool, error) {
	desired := int32(1)
	if dep.Spec.Replicas != nil {
		desired = *dep.Spec.Replicas
	}
	if desired <= 0 || dep.Status.ObservedGeneration < dep.Generation || dep.Status.Replicas != desired || dep.Status.UpdatedReplicas != desired || dep.Status.ReadyReplicas != desired || (dep.Status.TerminatingReplicas != nil && *dep.Status.TerminatingReplicas != 0) {
		return false, false, nil
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels{kube.OwnerLabel: binding}); err != nil {
		return false, false, err
	}
	if len(pods.Items) != int(desired) || r.Probe == nil {
		return false, false, nil
	}
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: binding + "-profile"}, cm); err != nil {
		return false, false, err
	}
	var local envoy.LocalWorkloadBinding
	localEnabled := cm.Data["local-workload.json"] != ""
	if localEnabled {
		if json.Unmarshal([]byte(cm.Data["local-workload.json"]), &local) != nil {
			return false, false, fmt.Errorf("invalid local identity")
		}
	}
	allAuditCFN := true
	for _, pod := range pods.Items {
		if localEnabled && len(local.Pods[string(pod.UID)]) == 0 {
			return false, false, nil
		}
		if pod.DeletionTimestamp != nil || pod.Annotations[kube.HashAnnotation] != cfgHash {
			return false, false, nil
		}
		ready := false
		for _, c := range pod.Status.Conditions {
			if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
				ready = true
			}
		}
		if !ready {
			return false, false, nil
		}
		proxy, auditCFN, err := r.Probe.Check(ctx, pod, r.Config.Release)
		if err != nil || !proxy {
			return proxy, auditCFN, err
		}
		allAuditCFN = allAuditCFN && auditCFN
	}
	return true, allAuditCFN, nil
}
