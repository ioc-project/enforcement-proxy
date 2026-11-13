// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
)

func ServiceLedgerName(binding string, uid types.UID) string {
	sum := sha256.Sum256([]byte(uid))
	return binding + "-svc-" + hex.EncodeToString(sum[:])[:10]
}

func ClientSelector(binding string) map[string]string {
	return map[string]string{kube.OwnerLabel: binding, RoleLabel: "client"}
}

func RetiredSelector(binding string) map[string]string {
	return map[string]string{kube.OwnerLabel: binding, RoleLabel: "retired"}
}

func (r *Builder) openShellLogicalService(ctx context.Context, service *corev1.Service, binding string) (*corev1.Service, error) {
	name := ServiceLedgerName(binding, service.UID)
	if service.Annotations[ServiceLedgerAnnotation] != name {
		return nil, errors.New("OpenShell Service ledger reference is invalid")
	}
	b := kube.Object(kube.BindingGVK, service.Namespace, binding)
	if err := r.Get(ctx, types.NamespacedName{Namespace: service.Namespace, Name: binding}, b); err != nil {
		return nil, err
	}
	ledger := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: service.Namespace, Name: name}, ledger); err != nil {
		return nil, err
	}
	if b.GetUID() == "" || ledger.UID == "" || ledger.Immutable == nil || !*ledger.Immutable || ledger.Labels[kube.OwnerLabel] != binding || ledger.Annotations[BindingUIDAnnotation] != string(b.GetUID()) || ledger.DeletionTimestamp != nil {
		return nil, errors.New("OpenShell Service ledger provenance is invalid")
	}
	original := &corev1.Service{}
	d := json.NewDecoder(strings.NewReader(ledger.Data["service.json"]))
	d.DisallowUnknownFields()
	if err := d.Decode(original); err != nil {
		return nil, errors.New("OpenShell Service ledger is invalid")
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("OpenShell Service ledger has trailing data")
	}
	if original.Name != service.Name || original.Namespace != service.Namespace || original.UID != service.UID || original.Annotations[ServiceLedgerAnnotation] != "" {
		return nil, errors.New("OpenShell Service ledger identifies another native Service")
	}
	return original, nil
}

func openShellTargetPort(port corev1.ServicePort, dep *appsv1.Deployment) (int, error) {
	if port.Port < 1 || port.Port > 65535 {
		return 0, errors.New("OpenShell invalid Service port")
	}
	n := int(port.TargetPort.IntVal)
	if port.TargetPort.Type == intstr.String {
		n = 0
		for _, c := range dep.Spec.Template.Spec.Containers {
			for _, p := range c.Ports {
				if p.Name == port.TargetPort.StrVal {
					if n != 0 {
						return 0, errors.New("OpenShell named target port ambiguous")
					}
					n = int(p.ContainerPort)
				}
			}
		}
	} else if n == 0 {
		n = int(port.Port)
	}
	if n < 1 || n > 65535 {
		return 0, errors.New("OpenShell Service target port unavailable")
	}
	return n, nil
}

func (r *Builder) validateOpenShellServiceEndpoints(ctx context.Context, service *corev1.Service, dep *appsv1.Deployment) error {
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(service.Namespace), client.MatchingLabels(service.Spec.Selector)); err != nil {
		return err
	}
	for _, pod := range pods.Items {
		if dep == nil {
			return errors.New("OpenShell retired Service still selects Pods")
		}
		if err := kube.ValidatePodOwner(ctx, r, pod, dep); err != nil {
			return errors.New("OpenShell Service selects foreign Pod owner")
		}
	}
	slices := &discoveryv1.EndpointSliceList{}
	if err := r.List(ctx, slices, client.InNamespace(service.Namespace), client.MatchingLabels{discoveryv1.LabelServiceName: service.Name}); err != nil {
		return err
	}
	for _, slice := range slices.Items {
		owner := metav1.GetControllerOf(&slice)
		if owner == nil || owner.Kind != "Service" || owner.UID != service.UID || owner.Name != service.Name || slice.DeletionTimestamp != nil {
			return errors.New("OpenShell EndpointSlice Service provenance is invalid")
		}
		if dep == nil {
			if len(slice.Endpoints) > 0 {
				return errors.New("OpenShell retired Service still has endpoints")
			}
			continue
		}
		for _, port := range service.Spec.Ports {
			target, err := openShellTargetPort(port, dep)
			if err != nil {
				return err
			}
			if len(slice.Endpoints) > 0 && !kube.ValidEndpointSlicePort(slice, port.Name, target) {
				return errors.New("OpenShell EndpointSlice port differs from Service")
			}
		}
		for _, endpoint := range slice.Endpoints {
			ref := endpoint.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.UID == "" || ref.Namespace != "" && ref.Namespace != service.Namespace || len(endpoint.Addresses) == 0 {
				return errors.New("OpenShell EndpointSlice requires exact local Pod identity")
			}
			pod := &corev1.Pod{}
			if err := r.Get(ctx, types.NamespacedName{Namespace: service.Namespace, Name: ref.Name}, pod); err != nil {
				return err
			}
			if pod.UID != ref.UID || !labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(pod.Labels)) {
				return errors.New("OpenShell EndpointSlice references replaced or unselected Pod")
			}
			if err := kube.ValidatePodOwner(ctx, r, *pod, dep); err != nil {
				return errors.New("OpenShell EndpointSlice Pod belongs to another Deployment")
			}
			for _, ip := range endpoint.Addresses {
				found := false
				for _, actual := range pod.Status.PodIPs {
					found = found || ip == actual.IP
				}
				if !found {
					return errors.New("OpenShell EndpointSlice address differs from actual Pod")
				}
			}
		}
	}
	return nil
}
