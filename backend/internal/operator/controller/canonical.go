// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	statusreport "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/status"
	nativeprobe "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/probe"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

const IdentityConfigLabel = "ioc.cisco.com/identity-config"

const identityRequestPrefix = "identity:"

const canonicalSourceAnnotation = "ioc.cisco.com/identity-source"

const identityEnvironmentAnnotation = "ioc.cisco.com/identity-environment"

type canonicalContext struct {
	source      *corev1.ConfigMap
	ids         reconciler.IdentityConfig
	profiles    map[string]string
	members     map[string]reconciler.WorkloadIdentity
	revision    string
	unsupported map[string][]string
	observedAt  time.Time
}

func (r *Reconciler) reconcileIdentity(ctx context.Context, name string) (ctrl.Result, error) {
	observedAt := time.Now()
	source := &corev1.ConfigMap{}
	sourceErr := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: name}, source)
	if sourceErr != nil && !apierrors.IsNotFound(sourceErr) {
		return ctrl.Result{}, sourceErr
	}
	// Reject active unsupported input before any write, including transition
	// cleanup. Existing bounded grants expire without renewal or reinterpretation.
	if sourceErr == nil && kube.OwnedByInstallation(source, r.Config) && source.DeletionTimestamp == nil && source.Labels[IdentityConfigLabel] == "true" {
		if adapter := source.Data["adapter"]; adapter != "envoy" && adapter != "openshell" {
			return ctrl.Result{}, fmt.Errorf("unsupported canonical adapter %q: only envoy and openshell are supported; explicit retirement or migration is required", adapter)
		}
	}
	// Deletion still works when the source has disappeared or its remaining
	// contents and the operator's release configuration are invalid.
	bindings, err := r.canonicalBindings(ctx, name)
	if err != nil {
		return ctrl.Result{}, err
	}
	for i := range bindings {
		binding := &bindings[i]
		if binding.GetDeletionTimestamp() != nil && binding.GetAnnotations()[openShellSourceAnnotation] == "true" && contains(binding.GetFinalizers(), finalizer) {
			return ctrl.Result{RequeueAfter: 5 * time.Second}, r.retireCanonicalOpenShell(ctx, binding)
		}
	}
	if apierrors.IsNotFound(sourceErr) {
		return ctrl.Result{}, r.retireCanonical(ctx, name, nil)
	}
	if !kube.OwnedByInstallation(source, r.Config) {
		// A deleted name may already belong to a new installation. Only retire
		// bindings independently verified as ours; never mutate the new source.
		return ctrl.Result{}, r.retireCanonical(ctx, name, nil)
	}
	if source.DeletionTimestamp != nil || source.Labels[IdentityConfigLabel] != "true" {
		return ctrl.Result{}, r.retireCanonical(ctx, name, nil)
	}
	namespace := source.Data["namespace"]
	if r.Config.Installation == "" || !contains(r.Config.WorkloadNamespaces, namespace) {
		_ = statusreport.Identity(ctx, r, source, "Pending", "MissingOrUnscopedInstallationInput")
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	ids, err := reconciler.DecodeIdentity(strings.NewReader(source.Data["identity.yaml"]))
	if err != nil {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, r.suspendCanonical(ctx, name, "InvalidIdentityConfiguration")
	}
	revision, err := ids.Revision()
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.rejectCanonicalConflicts(ctx, source, ids); err != nil {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, r.suspendCanonical(ctx, name, "ConflictingIdentityAssignment")
	}
	ready, err := r.prepareCanonicalTransition(ctx, source, ids)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	local := *r
	local.canonical = &canonicalContext{source: source, ids: ids, revision: revision, observedAt: observedAt}
	if source.Data["adapter"] == "openshell" {
		return local.reconcileCanonicalOpenShell(ctx, source, ids)
	}
	profiles, members, unsupported, err := r.envoyDiscovery().BuildTopology(ctx, namespace, ids)
	if err != nil {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, r.suspendCanonical(ctx, name, "IncompleteOrUnsupportedTopology")
	}
	local.Probe = nativeprobe.Observe(r.Probe, observedAt, r)
	local.canonical.profiles = profiles
	local.canonical.members = members
	local.canonical.unsupported = unsupported
	// This synthetic local association is never written as a CFN record. The
	// canonical MAS ID remains separate from the ConfigMap's Kubernetes name.
	mas := Object(corev1.SchemeGroupVersion.WithKind("ConfigMap"), namespace, name)
	mas.SetUID(source.UID)

	mas.Object["spec"] = map[string]interface{}{"masID": ids.MASID}
	names := make([]string, 0, len(members))
	for workload := range members {
		names = append(names, workload)
	}
	sort.Strings(names)
	// Retire removed or moved owners before mutating any replacement workload.
	if err := local.retireCanonical(ctx, name, members); err != nil {
		return ctrl.Result{}, err
	}
	for _, workload := range names {
		if _, supported := profiles[workload]; !supported {
			if err := local.pendingCanonicalBinding(ctx, mas, workload, "UnsupportedIntegration"); err != nil {
				return ctrl.Result{}, err
			}
			continue
		}
		if err := local.adopt(ctx, mas, workload); err != nil {
			return ctrl.Result{}, err
		}
	}
	if err := statusreport.Identity(ctx, r, source, "Prepared", "CanonicalBindingsReconciled"); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
}

func (r *Reconciler) rejectCanonicalConflicts(ctx context.Context, source *corev1.ConfigMap, ids reconciler.IdentityConfig) error {
	configs := &corev1.ConfigMapList{}
	if err := r.List(ctx, configs, client.InNamespace(r.Config.Namespace), client.MatchingLabels{IdentityConfigLabel: "true"}); err != nil {
		return err
	}
	references := map[string]bool{}
	for _, member := range ids.Workloads {
		references[member.Reference] = true
	}
	for _, other := range configs.Items {
		if other.Name == source.Name || other.Data["namespace"] != source.Data["namespace"] {
			continue
		}
		config, err := reconciler.DecodeIdentity(strings.NewReader(other.Data["identity.yaml"]))
		if err != nil {
			if kube.OwnedByInstallation(&other, r.Config) {
				return diagnosticError("another scoped identity configuration cannot be read completely")
			}
			continue
		}
		for _, member := range config.Workloads {
			if references[member.Reference] {
				return diagnosticError("workload is assigned by multiple identity configurations")
			}
		}
	}
	return nil
}

func (r *Reconciler) canonicalBindings(ctx context.Context, source string) ([]unstructured.Unstructured, error) {
	return kube.ListBindings(ctx, r, r.Config, source)
}

func (r *Reconciler) suspendCanonical(ctx context.Context, source, reason string) error {
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: source}, cm); err == nil && cm.Labels[IdentityConfigLabel] == "true" && kube.OwnedByInstallation(cm, r.Config) {
		if err := statusreport.Identity(ctx, r, cm, "Suspended", reason); err != nil {
			return err
		}
	}
	bindings, err := r.canonicalBindings(ctx, source)
	if err != nil {
		return err
	}
	for i := range bindings {
		binding := &bindings[i]
		if err := r.activation().Write(ctx, binding, nil, true, "Suspended"); err != nil {
			return err
		}
		if err := r.reporter().Fail(ctx, binding, reason); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reconciler) retireCanonical(ctx context.Context, source string, desired map[string]reconciler.WorkloadIdentity) error {
	bindings, err := r.canonicalBindings(ctx, source)
	if err != nil {
		return err
	}
	for i := range bindings {
		binding := &bindings[i]
		workload, _, _ := unstructured.NestedString(binding.Object, "spec", "workloadName")
		if member, ok := desired[workload]; ok && member.Reference == "kubernetes:"+binding.GetNamespace()+"/Deployment:"+workload {
			continue
		}
		if err := r.retireCanonicalBinding(ctx, binding); err != nil {
			return err
		}
	}
	// Retained transparent filters and retired gates hold admissions. Removing
	// interception while the application still runs would create a direct bypass.
	return nil
}

func (r *Reconciler) retireCanonicalBinding(ctx context.Context, binding *unstructured.Unstructured) error {
	if binding.GetAnnotations()[openShellSourceAnnotation] == "true" {
		return r.retireCanonicalOpenShell(ctx, binding)
	}
	if err := r.activation().Write(ctx, binding, nil, true, "Retired"); err != nil {
		return err
	}
	if err := r.reporter().Conditions(ctx, binding, map[string]bool{"Qualified": false}, "DesiredMemberRemoved"); err != nil {
		return err
	}
	return r.finishCanonicalRetirement(ctx, binding)
}

// Keep interception until the workload and its last Pods are gone.
func (r *Reconciler) finishCanonicalRetirement(ctx context.Context, binding *unstructured.Unstructured) error {
	workload, _, _ := unstructured.NestedString(binding.Object, "spec", "workloadName")
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: binding.GetNamespace(), Name: workload}, dep); err == nil {
		return nil
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(binding.GetNamespace())); err != nil {
		return err
	}
	// Labels alone cannot prove that every former application Pod is gone.
	// Retain the guard for Pods of the recorded Deployment's ReplicaSets too.
	deploymentUID, _, _ := unstructured.NestedString(binding.Object, "spec", "deploymentUID")
	replicas := &appsv1.ReplicaSetList{}
	if err := r.List(ctx, replicas, client.InNamespace(binding.GetNamespace())); err != nil {
		return err
	}
	ownedReplicas := map[types.UID]bool{}
	resolvedReplicas := map[types.UID]bool{}
	for _, replica := range replicas.Items {
		for _, owner := range replica.OwnerReferences {
			if owner.Kind == "Deployment" && owner.UID != "" && replica.UID != "" {
				resolvedReplicas[replica.UID] = true
			}
			if owner.Kind == "Deployment" && string(owner.UID) == deploymentUID && deploymentUID != "" {
				ownedReplicas[replica.UID] = true
			}
		}
	}
	for _, pod := range pods.Items {
		if pod.Labels[ownerLabel] == binding.GetName() {
			return nil
		}
		for _, owner := range pod.OwnerReferences {
			if owner.Kind == "ReplicaSet" && (ownedReplicas[owner.UID] || !resolvedReplicas[owner.UID]) {
				// After a ReplicaSet disappears, this Pod may still execute the
				// application. We cannot prove it unrelated from a missing owner.
				// Keep namespace-local protection until ownership resolves or the
				// orphan is removed; do not revoke any other MAS's runtime grants.
				return nil
			}
		}
	}
	for _, gvk := range append(resourceGVKs, corev1.SchemeGroupVersion.WithKind("ConfigMap")) {
		objects := &unstructured.UnstructuredList{}
		objects.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := r.List(ctx, objects, client.InNamespace(binding.GetNamespace()), client.MatchingLabels{ownerLabel: binding.GetName()}); err != nil {
			// An absent optional API has no remaining objects to clean up.
			// Real read/authorization errors still block finalizer removal.
			if gvk.Group != "" && meta.IsNoMatchError(err) {
				continue
			}
			return err
		}
		for i := range objects.Items {
			object := &objects.Items[i]
			uid, version := object.GetUID(), object.GetResourceVersion()
			if uid == "" || version == "" {
				return fmt.Errorf("retirement resource %s %s/%s lacks UID or resource version", gvk.Kind, object.GetNamespace(), object.GetName())
			}
			if err := r.Delete(ctx, object, client.Preconditions{UID: &uid, ResourceVersion: &version}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	// A retained retirement record may be explicitly adopted again. Keep its
	// cleanup finalizer until deletion is actually requested.
	if binding.GetDeletionTimestamp() == nil {
		return nil
	}
	base := binding.DeepCopy()
	retained := []string{}
	for _, value := range binding.GetFinalizers() {
		if value != finalizer {
			retained = append(retained, value)
		}
	}
	binding.SetFinalizers(retained)
	if reflect.DeepEqual(base.GetFinalizers(), retained) {
		return nil
	}
	return r.Patch(ctx, binding, client.MergeFrom(base))
}

// Retire prior namespace/adapters before creating any replacement component.
// In-place handover between different native integrations has no qualified
// protocol: retain its old interception, revoke admission and report the boundary.
func (r *Reconciler) prepareCanonicalTransition(ctx context.Context, source *corev1.ConfigMap, ids reconciler.IdentityConfig) (bool, error) {
	bindings, err := r.canonicalBindings(ctx, source.Name)
	if err != nil {
		return false, err
	}
	namespace, adapter := source.Data["namespace"], source.Data["adapter"]
	for i := range bindings {
		binding := &bindings[i]
		if binding.GetNamespace() != namespace {
			if err := r.retireCanonicalBinding(ctx, binding); err != nil {
				return false, err
			}
			continue
		}
		previous := "envoy"
		if binding.GetAnnotations()[openShellSourceAnnotation] == "true" {
			previous = "openshell"
		}
		if previous == adapter {
			continue
		}
		for _, member := range ids.Workloads {
			name, err := canonicalWorkloadName(member.Reference, namespace)
			if err != nil {
				return false, err
			}
			dep := &appsv1.Deployment{}
			if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, dep); apierrors.IsNotFound(err) {
				continue
			} else if err != nil {
				return false, err
			}
			if dep.Spec.Template.Labels[ownerLabel] == binding.GetName() || dep.Annotations[openShellBindingAnnotation] == binding.GetName() {
				return false, r.suspendCanonical(ctx, source.Name, "UnsupportedAdapterTransition")
			}
		}
		// New unowned workload references can use the selected adapter after the
		// previous deployment's gates have been retired. Never strip its templates.
		if err := r.retireCanonicalBinding(ctx, binding); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (r *Reconciler) autoLocalApprovals(ctx context.Context, dep *appsv1.Deployment, b *unstructured.Unstructured, identity envoy.WorkloadIdentity, cfgHash string) (*envoy.LocalWorkloadBinding, error) {
	guardImage, err := r.participants().GuardImage(ctx, dep)
	if err != nil {
		return nil, err
	}
	grant := &envoy.LocalWorkloadBinding{BindingUID: string(b.GetUID()), ConfigurationHash: cfgHash, Identity: identity, Pods: map[string][]string{}}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels{ownerLabel: b.GetName()}); err != nil {
		return nil, err
	}
	for _, pod := range pods.Items {
		sa := pod.Spec.ServiceAccountName
		if sa == "" {
			sa = "default"
		}
		if pod.DeletionTimestamp != nil || !canonicalPodReady(pod) || pod.Annotations[hashAnnotation] != cfgHash || sa != identity.ServiceAccount || !matchDeploymentSelector(dep, pod) {
			continue
		}
		if kube.ValidatePodOwner(ctx, r, pod, dep) != nil || validateCanonicalPodProtection(pod, dep, guardImage) != nil || validateAdmittedLocalArtifacts(pod, dep, r.Config.Release) != nil || r.Probe == nil {
			continue
		}
		if err := validateCanonicalAdmission(pod, *dep, r.canonical.members[dep.Name], r.canonical.ids.MASID); err != nil {
			continue
		}
		proxy, _, err := r.Probe.Check(ctx, pod, r.Config.Release)
		if err != nil || !proxy {
			continue
		}
		ips := []string{}
		for _, ip := range pod.Status.PodIPs {
			ips = append(ips, ip.IP)
		}
		if validateApprovedIPs(ips, pod.Status.PodIPs) != nil {
			continue
		}
		grant.Pods[string(pod.UID)] = ips
	}
	return grant, nil
}

func patchCanonicalRuntimeTemplate(dep *appsv1.Deployment) error {
	disabled := false
	dep.Spec.Template.Spec.AutomountServiceAccountToken = &disabled
	return nil
}

func (r *Reconciler) autoInboundApprovals(ctx context.Context, dep *appsv1.Deployment, b *unstructured.Unstructured, cfgHash string) (map[string][]string, error) {
	guardImage, err := r.participants().GuardImage(ctx, dep)
	if err != nil {
		return nil, err
	}
	result := map[string][]string{}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels{ownerLabel: b.GetName()}); err != nil {
		return nil, err
	}
	for _, pod := range pods.Items {
		if pod.DeletionTimestamp != nil || !canonicalPodReady(pod) || pod.Annotations[hashAnnotation] != cfgHash || !matchDeploymentSelector(dep, pod) || kube.ValidatePodOwner(ctx, r, pod, dep) != nil || validateCanonicalPodProtection(pod, dep, guardImage) != nil || validateAdmittedLocalArtifacts(pod, dep, r.Config.Release) != nil || validateCanonicalAdmission(pod, *dep, r.canonical.members[dep.Name], r.canonical.ids.MASID) != nil || r.Probe == nil {
			continue
		}
		proxy, _, err := r.Probe.Check(ctx, pod, r.Config.Release)
		if err != nil || !proxy {
			continue
		}
		ips := []string{}
		for _, ip := range pod.Status.PodIPs {
			ips = append(ips, ip.IP)
		}
		if validateApprovedIPs(ips, pod.Status.PodIPs) != nil {
			continue
		}
		result[string(pod.UID)] = ips
	}
	return result, nil
}

func (r *Reconciler) pendingCanonicalBinding(ctx context.Context, mas *unstructured.Unstructured, workload, reason string) error {
	b := Object(BindingGVK, mas.GetNamespace(), BindingName(mas.GetName(), workload))
	err := r.Get(ctx, client.ObjectKeyFromObject(b), b)
	if apierrors.IsNotFound(err) {
		b.Object["spec"] = map[string]interface{}{"masName": mas.GetName(), "masUID": string(mas.GetUID()), "masID": r.canonical.ids.MASID, "workloadName": workload, "deploymentUID": "", "profileName": r.canonical.source.Name, "configurationHash": "", "identityRevision": r.canonical.revision}
		b.SetAnnotations(map[string]string{canonicalSourceAnnotation: r.canonical.source.Name, kube.InstallationAnnotation: kube.InstallationOwner(r.Config)})
		b.SetFinalizers([]string{finalizer})
		if err := r.Create(ctx, b); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if !kube.OwnedByInstallation(b, r.Config) {
		return diagnosticError("binding belongs to another or unknown installation")
	}
	if err := r.reporter().Fail(ctx, b, reason); err != nil {
		return err
	}
	return r.activation().Write(ctx, b, nil, true, "Pending")
}
