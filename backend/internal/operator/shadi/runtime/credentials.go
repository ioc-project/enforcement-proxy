// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"sort"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	shadiverifier "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/shadi"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

// SHADiCredentialInstaller sends bounded credentials to an individually verified
// waiting init container. Keys never occur in command arguments, status, or logs.
type SHADiCredentialInstaller interface {
	InstallSHADiCredentials(context.Context, corev1.Pod, string, map[string][]byte) error
}

// Physical credential receipts survive controller restart. Each immutable Secret
// is controller-namespace-only and binds one Pod UID, owner UID, generation and
// host name; applications never receive API access to these Secrets.
func (r *Runtime) Physical(ctx context.Context, binding string, plan reconciler.HTTPPlan, opts reconciler.SHADiOptions, deps map[string]*appsv1.Deployment, stable map[string][]byte) ([]shadiverifier.Host, bool, error) {
	installer, ok := r.Probe.(SHADiCredentialInstaller)
	if !ok {
		return nil, false, nil
	}
	signer := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: "ioc-shadi-signer-" + common.Hash([]byte(r.Config.Installation))[:20]}, signer); err != nil {
		return nil, false, err
	}
	registry := []shadiverifier.Host{}
	complete := true
	for depName, dep := range deps {
		pods := &corev1.PodList{}
		if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels(dep.Spec.Selector.MatchLabels)); err != nil {
			return nil, false, err
		}
		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		observed := int32(0)
		for _, pod := range pods.Items {
			if pod.DeletionTimestamp != nil {
				continue
			}
			if pod.Annotations[kube.HashAnnotation] != plan.Generation || pod.Labels[kube.OwnerLabel] != binding || pod.UID == "" || kube.ValidatePodOwner(ctx, r, pod, dep) != nil {
				complete = false
				continue
			}
			public, image := "", ""
			for _, init := range dep.Spec.Template.Spec.InitContainers {
				if init.Name == nodeguard.InitName {
					image = init.Image
					for _, env := range init.Env {
						if env.Name == "IOC_NODE_GUARD_PUBLIC_KEY" {
							public = env.Value
						}
					}
				}
			}
			if nodeguard.ValidateStartup(pod, image, public, "shadi-ipc") != nil || nodeguard.ValidateReceipt(pod, public, "shadi-ipc") != nil {
				complete = false
				continue
			}
			observed++
			for host, h := range plan.SHADi.Hosts {
				if h.Workload != depName {
					continue
				}
				initName := shadiadapter.InitName(host)
				var expected, actual *corev1.Container
				for i := range dep.Spec.Template.Spec.InitContainers {
					if dep.Spec.Template.Spec.InitContainers[i].Name == initName {
						expected = &dep.Spec.Template.Spec.InitContainers[i]
					}
				}
				for i := range pod.Spec.InitContainers {
					if pod.Spec.InitContainers[i].Name == initName {
						actual = &pod.Spec.InitContainers[i]
					}
				}
				if expected == nil || actual == nil || actual.Image != expected.Image || !shadiadapter.EqualInit(*actual, *expected) {
					return nil, false, fmt.Errorf("admitted trusted initializer differs")
				}
				receiptName := binding + "-physical-" + common.Hash([]byte(plan.Generation + "|" + host + "|" + string(pod.UID)))[:20]
				receipt := &corev1.Secret{}
				err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: receiptName}, receipt)
				if apierrors.IsNotFound(err) {
					directory, identity, expiry, e := reconciler.IssueSHADiPhysicalHost(h, stable, opts, signer.Data["ca.crt"], signer.Data["ca.key"], string(pod.UID))
					if e != nil {
						return nil, false, e
					}
					raw, _ := json.Marshal(identity)
					receipt = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: receiptName, Namespace: r.Config.Namespace, Labels: map[string]string{kube.OwnerLabel: binding}, Annotations: map[string]string{"pod-uid": string(pod.UID), "deployment-uid": string(dep.UID), "host": host, "generation": plan.Generation, "identity": string(raw), "expires-at": expiry.UTC().Format(time.RFC3339Nano)}}, Immutable: boolPointer(true), Data: directory}
					if err = r.Create(ctx, receipt); err != nil {
						return nil, false, err
					}
				} else if err != nil {
					return nil, false, err
				}
				if receipt.Labels[kube.OwnerLabel] != binding || receipt.Annotations["pod-uid"] != string(pod.UID) || receipt.Annotations["deployment-uid"] != string(dep.UID) || receipt.Annotations["generation"] != plan.Generation || receipt.Annotations["host"] != host {
					return nil, false, fmt.Errorf("physical credential ownership differs")
				}
				expiry, e := time.Parse(time.RFC3339Nano, receipt.Annotations["expires-at"])
				if e != nil || !time.Now().Add(30*time.Second).Before(expiry) {
					return nil, false, fmt.Errorf("physical credential expired")
				}
				var identity shadiverifier.Host
				if json.Unmarshal([]byte(receipt.Annotations["identity"]), &identity) != nil {
					return nil, false, fmt.Errorf("physical identity receipt invalid")
				}
				status := (*corev1.ContainerStatus)(nil)
				for i := range pod.Status.InitContainerStatuses {
					if pod.Status.InitContainerStatuses[i].Name == initName {
						status = &pod.Status.InitContainerStatuses[i]
					}
				}
				if status == nil {
					complete = false
					continue
				}
				if status.State.Running != nil {
					if err := installer.InstallSHADiCredentials(ctx, pod, initName, receipt.Data); err != nil {
						return nil, false, err
					}
					if receipt.Annotations["installed"] != "true" {
						before := receipt.DeepCopy()
						receipt.Annotations["installed"] = "true"
						if err := r.Patch(ctx, receipt, client.MergeFrom(before)); err != nil {
							return nil, false, err
						}
					}
					complete = false
					continue
				}
				if status.State.Terminated != nil && status.State.Terminated.ExitCode == 0 && receipt.Annotations["installed"] != "true" {
					// The ready write can complete before exec returns its acknowledgement.
					// A finished init cannot accept another install. Never infer proof from
					// exit status: revoke admission, then replace only this observed Pod.
					b := kube.Object(kube.BindingGVK, pod.Namespace, binding)
					if err := r.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
						return nil, false, err
					}
					generation, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
					if generation != plan.Generation || pod.ResourceVersion == "" {
						return nil, false, fmt.Errorf("unacknowledged physical installation generation changed")
					}
					if err := r.Revoke(ctx, b, "Prepared"); err != nil {
						return nil, false, err
					}
					uid, version := pod.UID, pod.ResourceVersion
					if err := r.Delete(ctx, &pod, client.Preconditions{UID: &uid, ResourceVersion: &version}); err != nil && !apierrors.IsNotFound(err) {
						return nil, false, err
					}
					return nil, false, nil
				}
				if status.State.Terminated == nil || status.State.Terminated.ExitCode != 0 || receipt.Annotations["installed"] != "true" {
					complete = false
					continue
				}
				registry = append(registry, identity)
			}
		}
		if observed != desired || desired < 1 {
			complete = false
		}
	}
	sort.Slice(registry, func(i, j int) bool { return registry[i].CertificateURI < registry[j].CertificateURI })
	return registry, complete, nil
}
