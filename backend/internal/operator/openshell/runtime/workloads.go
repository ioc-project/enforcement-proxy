// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	state "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/state"
	topology "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
)

func (r *Runtime) ManagedPod(ctx context.Context, b *unstructured.Unstructured, role, image string) (corev1.Pod, bool, error) {
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: b.GetNamespace(), Name: b.GetName() + "-" + role}, dep); apierrors.IsNotFound(err) {
		return corev1.Pod{}, false, nil
	} else if err != nil {
		return corev1.Pod{}, false, err
	}
	if dep.UID == "" || dep.DeletionTimestamp != nil || dep.Labels[kube.OwnerLabel] != b.GetName() || dep.Annotations[nativeopenshell.BindingUIDAnnotation] != string(b.GetUID()) || dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 || dep.Status.ObservedGeneration != dep.Generation || dep.Status.UpdatedReplicas != 1 || dep.Status.AvailableReplicas != 1 {
		return corev1.Pod{}, false, nil
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(b.GetNamespace()), client.MatchingLabels(map[string]string{kube.OwnerLabel: b.GetName(), topology.RoleLabel: role})); err != nil {
		return corev1.Pod{}, false, err
	}
	if len(pods.Items) != 1 {
		return corev1.Pod{}, false, nil
	}
	pod := pods.Items[0]
	if pod.UID == "" || pod.DeletionTimestamp != nil || !kube.PodReady(pod) || kube.ValidatePodOwner(ctx, r, pod, dep) != nil || pod.Annotations[kube.HashAnnotation] != dep.Spec.Template.Annotations[kube.HashAnnotation] || pod.Annotations[nativeopenshell.BindingUIDAnnotation] != string(b.GetUID()) || len(pod.Spec.Containers) != 1 || pod.Spec.Containers[0].Image != image || pod.Spec.HostNetwork || pod.Spec.HostPID || pod.Spec.HostIPC {
		return corev1.Pod{}, false, nil
	}
	if !reflect.DeepEqual(pod.Spec.Volumes, dep.Spec.Template.Spec.Volumes) {
		// The API defaults volume modes/projections. Compare the controller-owned
		// subset in its independent Pod spec rather than accepting arbitrary mounts.
		desired := &corev1.Pod{Spec: dep.Spec.Template.Spec}
		if !reflect.DeepEqual(openShellVolumeSources(desired.Spec.Volumes), openShellVolumeSources(pod.Spec.Volumes)) {
			return corev1.Pod{}, false, nil
		}
	}
	if len(pod.Status.ContainerStatuses) != 1 || pod.Status.ContainerStatuses[0].ContainerID == "" || pod.Status.ContainerStatuses[0].ImageID == "" || pod.Status.ContainerStatuses[0].RestartCount != 0 || pod.Status.ContainerStatuses[0].State.Running == nil {
		return corev1.Pod{}, false, nil
	}
	return pod, true, nil
}

func openShellVolumeSources(volumes []corev1.Volume) map[string]string {
	out := map[string]string{}
	for _, v := range volumes {
		switch {
		case v.Secret != nil:
			out[v.Name] = "secret:" + v.Secret.SecretName
		case v.ConfigMap != nil:
			out[v.Name] = "configmap:" + v.ConfigMap.Name
		case v.Projected != nil:
			raw, _ := json.Marshal(v.Projected.Sources)
			out[v.Name] = "projected:" + string(raw)
		case v.EmptyDir != nil:
			out[v.Name] = "emptydir"
		case v.PersistentVolumeClaim != nil:
			out[v.Name] = "pvc:" + v.PersistentVolumeClaim.ClaimName
		default:
			out[v.Name] = "unsupported"
		}
	}
	return out
}

func (r *Runtime) AdministrativePod(ctx context.Context, b *unstructured.Unstructured, runtime map[string]string) (corev1.Pod, bool, error) {
	return r.ManagedPod(ctx, b, "client", runtime["OPENSHELL_CLIENT_IMAGE"])
}

func (r *Runtime) StopOriginals(ctx context.Context, b *unstructured.Unstructured, plan topology.Plan) error {
	for _, name := range kube.Keys(plan.Workloads) {
		w := plan.Workloads[name]
		dep := &appsv1.Deployment{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(w.Deployment), dep); err != nil {
			return err
		}
		if dep.UID != w.Deployment.UID || dep.ResourceVersion != w.Deployment.ResourceVersion || dep.DeletionTimestamp != nil || dep.Annotations[topology.BindingAnnotation] != "" && dep.Annotations[topology.BindingAnnotation] != b.GetName() {
			return errors.New("source Deployment owner changed")
		}
		// Optimistic locking prevents overwriting a new owner edit while quiescing.
		before := dep.DeepCopy()
		if dep.Annotations == nil {
			dep.Annotations = map[string]string{}
		}
		dep.Annotations[topology.BindingAnnotation] = b.GetName()
		dep.Annotations[topology.ReplicasAnnotation] = strconv.Itoa(int(w.Replicas))
		zero := int32(0)
		dep.Spec.Replicas = &zero
		if reflect.DeepEqual(before.Spec, dep.Spec) && reflect.DeepEqual(before.Annotations, dep.Annotations) {
			continue
		}
		if err := r.Patch(ctx, dep, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) OriginalsAbsent(ctx context.Context, plan topology.Plan) (bool, error) {
	namespace := ""
	owners := map[types.UID]bool{}
	for _, w := range plan.Workloads {
		owners[w.Deployment.UID] = true
		namespace = w.Deployment.Namespace
		dep := &appsv1.Deployment{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(w.Deployment), dep); err != nil {
			return false, err
		}
		if dep.UID != w.Deployment.UID || dep.Spec.Replicas == nil || *dep.Spec.Replicas != 0 {
			return false, nil
		}
	}
	rs := &appsv1.ReplicaSetList{}
	if err := r.List(ctx, rs, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	owned := map[types.UID]bool{}
	resolved := map[types.UID]bool{}
	for _, replica := range rs.Items {
		resolved[replica.UID] = true
		for _, owner := range replica.OwnerReferences {
			if owner.Kind == "Deployment" && owners[owner.UID] {
				owned[replica.UID] = true
			}
		}
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	for _, pod := range pods.Items {
		for _, owner := range pod.OwnerReferences {
			if owner.Kind == "ReplicaSet" && (owned[owner.UID] || !resolved[owner.UID]) {
				return false, nil
			}
		}
	}
	return true, nil
}

func (r *Runtime) RouteServices(ctx context.Context, b *unstructured.Unstructured, plan topology.Plan) error {
	for _, name := range kube.Keys(plan.Services) {
		original := plan.Services[name]
		ledgerName := topology.ServiceLedgerName(b.GetName(), original.UID)
		raw, _ := json.Marshal(original)
		if len(raw) > 1<<20 {
			return errors.New("Service ledger exceeds limit")
		}
		ledger := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ledgerName, Namespace: b.GetNamespace(), Labels: map[string]string{kube.OwnerLabel: b.GetName()}, Annotations: map[string]string{nativeopenshell.BindingUIDAnnotation: string(b.GetUID())}}, Immutable: boolPointer(true), Data: map[string]string{"service.json": string(raw)}}
		if err := kube.UpsertAdapterObject(ctx, r, ledger, b.GetName()); err != nil {
			return err
		}
		current := &corev1.Service{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(&original), current); err != nil {
			return err
		}
		if current.UID != original.UID || current.DeletionTimestamp != nil {
			return errors.New("Service owner changed")
		}
		prior := current.Annotations[topology.ServiceLedgerAnnotation]
		if prior != "" && prior != ledgerName {
			return errors.New("foreign Service routing ledger")
		}
		routed := original.Spec.DeepCopy()
		routed.Selector = topology.ClientSelector(b.GetName())
		for i, port := range original.Spec.Ports {
			tunnel, ok := plan.Tunnels[name+":"+strconv.Itoa(int(port.Port))]
			if !ok {
				return errors.New("Service port has no generated native tunnel")
			}
			routed.Ports[i].TargetPort = intstr.FromInt(tunnel.LocalPort)
		}
		// Accept the planned original or an already applied/drained route, never
		// map a stale port index onto a concurrently edited Service.
		retired := original.Spec.DeepCopy()
		retired.Selector = topology.RetiredSelector(b.GetName())
		if !reflect.DeepEqual(current.Spec, original.Spec) && !(prior == ledgerName && (reflect.DeepEqual(current.Spec, *routed) || reflect.DeepEqual(current.Spec, *retired))) {
			return errors.New("Service routing shape changed")
		}
		before := current.DeepCopy()
		if current.Annotations == nil {
			current.Annotations = map[string]string{}
		}
		current.Annotations[topology.ServiceLedgerAnnotation] = ledgerName
		current.Spec = *routed
		if reflect.DeepEqual(before.Spec, current.Spec) && reflect.DeepEqual(before.Annotations, current.Annotations) {
			continue
		}
		if err := r.Patch(ctx, current, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return err
		}
	}
	return nil
}

// Native deletion is scoped by the saved UUID AND three authenticated labels.
// A lost acknowledgement is retried from complete owned inventory; receipts are
// retained until native and Kubernetes resources confirm deletion.
func (r *Runtime) RetireSandboxes(ctx context.Context, b *unstructured.Unstructured, receipt state.Receipt, runtime map[string]string) (bool, error) {
	if err := r.Revoke(ctx, b, "Retired"); err != nil {
		return false, err
	}
	// Forwarding processes exit when their sandbox is deleted. Roll the owned
	// client to administration-only before deletion so cleanup can still retry.
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: b.GetNamespace(), Name: b.GetName() + "-client"}, dep); err != nil {
		return false, err
	}
	if err := r.CheckOwned(ctx, b, dep); err != nil {
		return false, err
	}
	desiredImage := runtime["OPENSHELL_CLIENT_IMAGE"]
	if dep.DeletionTimestamp != nil || len(dep.Spec.Template.Spec.Containers) != 1 || desiredImage == "" {
		return false, errors.New("native retirement client differs")
	}
	command := []string{"python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--kubernetes-admin", "/run/ioc/receipt.json"}
	hash := common.Hash([]byte("retire:" + receipt.Generation + "|" + desiredImage))
	// Runtime configuration is the protected desired image. Roll the owned client
	// before issuing cleanup commands; AdministrativePod below qualifies its new
	// physical Pod and exact image, so the previous client is never trusted here.
	if dep.Spec.Template.Spec.Containers[0].Image != desiredImage || !reflect.DeepEqual(dep.Spec.Template.Spec.Containers[0].Command, command) || dep.Spec.Template.Annotations[kube.HashAnnotation] != hash {
		before := dep.DeepCopy()
		dep.Spec.Template.Spec.Containers[0].Image = desiredImage
		dep.Spec.Template.Spec.Containers[0].Command = command
		if dep.Spec.Template.Annotations == nil {
			dep.Spec.Template.Annotations = map[string]string{}
		}
		dep.Spec.Template.Annotations[kube.HashAnnotation] = hash
		return false, r.Patch(ctx, dep, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	}
	pod, ready, err := r.AdministrativePod(ctx, b, runtime)
	if err != nil || !ready {
		return false, errors.New("native retirement client unavailable")
	}
	all, err := r.Native.Inventory(ctx, pod, b.GetName(), receipt.Owner)
	if err != nil {
		return false, err
	}
	byName := map[string]native.Binding{}
	for _, s := range receipt.Sandboxes {
		byName[s.Name] = s
	}
	for _, s := range all {
		bound, ok := byName[s.Name]
		if !ok {
			return false, errors.New("unrecorded native sandbox prevents retirement")
		}
		if bound.ID == "" {
			bound.ID = s.ID
		}
		if s.Owned(bound, receipt.Owner, receipt.Generation) != nil {
			return false, errors.New("native retirement ownership differs")
		}
		if _, err := r.Native.Command(ctx, pod, b.GetName(), 30*time.Second, nil, nil, "sandbox", "delete", bound.Name); err != nil {
			return false, err
		}
		return false, nil
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(b.GetNamespace())); err != nil {
		return false, err
	}
	for _, bound := range receipt.Sandboxes {
		for _, version := range []string{"v1beta1", "v1alpha1"} {
			cr := kube.Object(openShellSandboxGVK(version), b.GetNamespace(), "default--"+bound.Name)
			err := r.Get(ctx, client.ObjectKeyFromObject(cr), cr)
			if err == nil {
				return false, nil
			}
			if !apierrors.IsNotFound(err) && !isMissingOpenShellAPI(err) {
				return false, err
			}
		}
		// A deleted Sandbox CR can leave running or terminating Pods behind.
		// Keep the receipt and finalizer until the last physical process is gone.
		for _, pod := range pods.Items {
			if bound.ID != "" && (pod.Labels["openshell.ai/boundary-pair"] == bound.ID || pod.Annotations["openshell.ai/sandbox-id"] == bound.ID) {
				return false, nil
			}
			for _, owner := range pod.OwnerReferences {
				if owner.Kind == "Sandbox" && strings.HasPrefix(owner.APIVersion, "agents.x-k8s.io/") && owner.Name == "default--"+bound.Name {
					return false, nil
				}
			}
		}
	}
	// Do not reactivate originals or remove protection during retirement.
	return true, nil
}

func openShellSandboxGVK(version string) schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: "agents.x-k8s.io", Version: version, Kind: "Sandbox"}
}

func isMissingOpenShellAPI(err error) bool { return meta.IsNoMatchError(err) }
