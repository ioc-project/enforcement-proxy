// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package qualification

import (
	"context"
	"encoding/json"
	"fmt"
	"sigs.k8s.io/yaml"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
)

type Probe interface {
	Check(context.Context, corev1.Pod, common.Release) (bool, bool, error)
	CheckProjection(context.Context, corev1.Pod, string) error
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
			if object.GetLabels()[kube.OwnerLabel] == binding && (gvk.Kind != "NetworkPolicy" || object.GetName() == binding+"-egress") {
				continue
			}
			if gvk.Kind == "NetworkPolicy" {
				var policy networkingv1.NetworkPolicy
				if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, &policy); err != nil {
					return err
				}
				egress := false
				for _, kind := range policy.Spec.PolicyTypes {
					if kind == networkingv1.PolicyTypeEgress {
						egress = true
					}
				}
				if len(policy.Spec.PolicyTypes) == 0 && len(policy.Spec.Egress) > 0 {
					egress = true
				}
				if !egress {
					continue
				}
				selector, err := metav1.LabelSelectorAsSelector(&policy.Spec.PodSelector)
				if err != nil {
					return err
				}
				if selector.Matches(labels.Set(dep.Spec.Template.Labels)) {
					return fmt.Errorf("additional egress NetworkPolicy conflicts with protected redirect")
				}
				continue
			}
			// Registry metadata grants no filter bypass; active TLS clusters are qualified.
			if gvk.Kind == "ServiceEntry" {
				continue
			}
			path := []string{"spec", "selector", "matchLabels"}
			if gvk.Kind == "DestinationRule" {
				compatible, err := r.compatibleMeshDestination(ctx, object, dep.Namespace)
				if err != nil {
					return err
				}
				if compatible {
					continue
				}
				path = []string{"spec", "workloadSelector", "matchLabels"}
			}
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
	var profile envoy.SidecarSpec
	if yaml.UnmarshalStrict([]byte(cm.Data["sidecar-spec.yaml"]), &profile) == nil && profile.Mediation != nil && profile.Mediation.Outbound != nil && profile.Mediation.Outbound.UnmatchedAction == "deny" {
		policy := &networkingv1.NetworkPolicy{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: binding + "-egress"}, policy); err != nil {
			return false, false, err
		}
		var desired networkingv1.NetworkPolicy
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(install.EgressFence(dep.Namespace, binding).Object, &desired); err != nil {
			return false, false, err
		}
		actualJSON, _ := json.Marshal(policy.Spec)
		desiredJSON, _ := json.Marshal(desired.Spec)
		if policy.Labels[kube.OwnerLabel] != binding || string(actualJSON) != string(desiredJSON) {
			return false, false, fmt.Errorf("protected egress fence differs from desired generation")
		}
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
		if err := nodeguard.ValidateReceipt(pod, r.Config.Release.NodeGuardPublicKey, "envoy"); err != nil {
			return false, false, err
		}
		if err := nodeguard.ValidateStartup(pod, r.Config.Release.NodeGuardImage, r.Config.Release.NodeGuardPublicKey, "envoy"); err != nil {
			return false, false, err
		}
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
		// The initial transport probe is also used to issue the grant. Only
		// require its projection here, after the operator has published it.
		if localEnabled {
			if err := r.Probe.CheckProjection(ctx, pod, cm.Data["local-workload.json"]); err != nil {
				return false, false, err
			}
		}
		allAuditCFN = allAuditCFN && auditCFN
	}
	return true, allAuditCFN, nil
}
