// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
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
	err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: name}, source)
	if apierrors.IsNotFound(err) {
		return ctrl.Result{}, r.retireCanonical(ctx, name, nil)
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	if source.DeletionTimestamp != nil || source.Labels[IdentityConfigLabel] != "true" {
		return ctrl.Result{}, r.retireCanonical(ctx, name, nil)
	}
	namespace := source.Data["namespace"]
	if r.Config.Installation == "" || !contains(r.Config.WorkloadNamespaces, namespace) {
		_ = r.reportIdentity(ctx, source, "Pending", "MissingOrUnscopedInstallationInput")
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
	if source.Data["adapter"] != "envoy" {
		return local.reconcileCanonicalSHADi(ctx, source, ids)
	}
	profiles, members, unsupported, err := r.buildCanonicalTopology(ctx, namespace, ids)
	if err != nil {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, r.suspendCanonical(ctx, name, "IncompleteOrUnsupportedTopology")
	}
	local.Probe = observeProbe(r.Probe, observedAt, r)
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
	if err := r.reportIdentity(ctx, source, "Prepared", "CanonicalBindingsReconciled"); err != nil {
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
			return diagnosticError("another scoped identity configuration cannot be read completely")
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
	var result []unstructured.Unstructured
	for _, namespace := range r.Config.WorkloadNamespaces {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(BindingGVK.GroupVersion().WithKind("MediationBindingList"))
		if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
			return nil, err
		}
		for _, binding := range list.Items {
			if binding.GetAnnotations()[canonicalSourceAnnotation] == source {
				result = append(result, binding)
			}
		}
	}
	return result, nil
}

func (r *Reconciler) suspendCanonical(ctx context.Context, source, reason string) error {
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: source}, cm); err == nil && cm.Labels[IdentityConfigLabel] == "true" {
		if err := r.reportIdentity(ctx, cm, "Suspended", reason); err != nil {
			return err
		}
	}
	bindings, err := r.canonicalBindings(ctx, source)
	if err != nil {
		return err
	}
	for i := range bindings {
		binding := &bindings[i]
		if _, err := r.retirePublishedSHADiHosts(ctx, binding); err != nil {
			return err
		}
		if err := r.writeCanonicalGrant(ctx, binding, nil, true, "Suspended"); err != nil {
			return err
		}
		if err := r.fail(ctx, binding, reason); err != nil {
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
	if _, err := r.retirePublishedSHADiHosts(ctx, binding); err != nil {
		return err
	}
	if err := r.writeCanonicalGrant(ctx, binding, nil, true, "Retired"); err != nil {
		return err
	}
	if err := r.status(ctx, binding, map[string]bool{"Qualified": false}, "DesiredMemberRemoved"); err != nil {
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
			// Istio is optional for native SHADi. Missing optional mappings do
			// not imply a cleanup failure; real read/authorization errors do.
			if gvk.Group != "" && meta.IsNoMatchError(err) {
				continue
			}
			return err
		}
		for i := range objects.Items {
			if err := r.Delete(ctx, &objects.Items[i]); err != nil && !apierrors.IsNotFound(err) {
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
		if adapter != "envoy" && adapter != "shadi" {
			continue
		}
		previous := "envoy"
		if binding.GetAnnotations()[shadiCredentialEpoch] != "" {
			previous = "shadi"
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
			if dep.Spec.Template.Labels[ownerLabel] == binding.GetName() {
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

func (r *Reconciler) writeCanonicalGrant(ctx context.Context, b *unstructured.Unstructured, pods map[string][]string, revoked bool, phase string, credentialExpiry ...time.Time) error {
	if !revoked {
		if b.GetDeletionTimestamp() != nil {
			return diagnosticError("retiring binding cannot be activated")
		}
		if r.canonical == nil || r.canonical.source == nil || r.canonical.observedAt.IsZero() || !time.Now().Before(r.canonical.observedAt.Add(runtimegate.DefaultMaxLease)) {
			return diagnosticError("fresh canonical observation is required for activation")
		}
		current := &corev1.ConfigMap{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(r.canonical.source), current); err != nil {
			return err
		}
		if current.DeletionTimestamp != nil || current.UID != r.canonical.source.UID || current.ResourceVersion != r.canonical.source.ResourceVersion {
			return diagnosticError("canonical configuration changed during qualification")
		}
	}
	base := b.DeepCopy()
	raw, _, _ := unstructured.NestedMap(b.Object, "status", "runtimeGate")
	var prior runtimegate.KubernetesGrant
	encoded, _ := json.Marshal(raw)
	_ = json.Unmarshal(encoded, &prior)
	generation, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
	epoch := r.Config.Installation + ":" + string(b.GetUID())
	grant := runtimegate.KubernetesGrant{State: runtimegate.State{Epoch: epoch, Generation: generation, Revision: prior.Revision + 1, Revoked: revoked, ExpiresAt: time.Now().UTC().Add(runtimegate.DefaultMaxLease)}, Pods: pods}
	if r.canonical != nil && !r.canonical.observedAt.IsZero() {
		bound := r.canonical.observedAt.Add(runtimegate.DefaultMaxLease)
		if bound.Before(grant.ExpiresAt) {
			grant.ExpiresAt = bound.UTC()
		}
	}
	for _, expiry := range credentialExpiry {
		if !expiry.IsZero() && expiry.Before(grant.ExpiresAt) {
			grant.ExpiresAt = expiry.UTC()
		}
	}
	if !revoked && !time.Now().Before(grant.ExpiresAt) {
		return diagnosticError("canonical observation expired during qualification")
	}
	if pods == nil {
		grant.Pods = map[string][]string{}
	}
	if revoked {
		grant.ExpiresAt = time.Now().UTC()
		currentPhase, _, _ := unstructured.NestedString(b.Object, "status", "phase")
		if prior.Revoked && prior.Generation == generation && prior.Epoch == epoch && reflect.DeepEqual(prior.Pods, grant.Pods) && currentPhase == phase {
			return nil
		}
	}
	encoded, _ = json.Marshal(grant)
	var object map[string]interface{}
	_ = json.Unmarshal(encoded, &object)
	_ = unstructured.SetNestedMap(b.Object, object, "status", "runtimeGate")
	if r.canonical != nil && r.canonical.profiles != nil {
		workload, _, _ := unstructured.NestedString(b.Object, "spec", "workloadName")
		var spec envoy.SidecarSpec
		_ = json.Unmarshal([]byte(r.canonical.profiles[workload]), &spec)
		mediated := int64(0)
		if spec.Mediation != nil {
			mediated = int64(len(spec.Mediation.Inbound.Routes) + len(spec.Mediation.Outbound.Routes))
		}
		unsupported := []interface{}{}
		for _, reason := range r.canonical.unsupported[workload] {
			unsupported = append(unsupported, reason)
		}
		_ = unstructured.SetNestedMap(b.Object, map[string]interface{}{"mediated": mediated, "unsupported": unsupported}, "status", "coverage")
	}
	_ = unstructured.SetNestedField(b.Object, phase, "status", "phase")
	_ = unstructured.SetNestedField(b.Object, generation, "status", "desiredGeneration")
	if !revoked {
		_ = unstructured.SetNestedField(b.Object, generation, "status", "appliedGeneration")
	}
	_ = unstructured.SetNestedField(b.Object, time.Now().UTC().Format(time.RFC3339Nano), "status", "observedAt")
	return r.Status().Patch(ctx, b, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
}

func (r *Reconciler) autoLocalApprovals(ctx context.Context, dep *appsv1.Deployment, b *unstructured.Unstructured, identity envoy.WorkloadIdentity, cfgHash string) (*envoy.LocalWorkloadBinding, error) {
	guardImage, err := r.canonicalGuardImage(ctx, dep)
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
		if r.validateLocalPodOwner(ctx, pod, dep) != nil || validateCanonicalPodProtection(pod, dep, guardImage) != nil || validateAdmittedLocalArtifacts(pod, dep, r.Config.Release) != nil || r.Probe == nil {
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

// Application IDs are rollout-owned values. Connection destinations stay intact.
type identityEnvironment struct {
	Before  map[string]map[string]*corev1.EnvVar `json:"before"`
	Applied map[string]map[string]corev1.EnvVar  `json:"applied"`
}

func patchCanonicalEnvironment(dep *appsv1.Deployment, identity reconciler.WorkloadIdentity, mas string) error {
	ledger := identityEnvironment{Before: map[string]map[string]*corev1.EnvVar{}, Applied: map[string]map[string]corev1.EnvVar{}}
	if raw := dep.Spec.Template.Annotations[identityEnvironmentAnnotation]; raw != "" {
		if json.Unmarshal([]byte(raw), &ledger) != nil || ledger.Before == nil || ledger.Applied == nil {
			return diagnosticError("invalid identity environment ownership ledger")
		}
	}
	values := map[string]string{"MAS_ID": mas, "WORKSPACE": "default", "AGENT_ID": "", "MCP_SERVER_ID": ""}
	if identity.Kind == reconciler.AgentResource {
		values["AGENT_ID"] = identity.AgentID
	} else {
		values["MCP_SERVER_ID"] = identity.MCPServerID
	}
	for i := range dep.Spec.Template.Spec.Containers {
		container := &dep.Spec.Template.Spec.Containers[i]
		if container.Name == "istio-proxy" {
			continue
		}
		if ledger.Before[container.Name] == nil {
			ledger.Before[container.Name] = map[string]*corev1.EnvVar{}
		}
		if ledger.Applied[container.Name] == nil {
			ledger.Applied[container.Name] = map[string]corev1.EnvVar{}
		}
		for key, value := range values {
			index := -1
			for j, item := range container.Env {
				if item.Name == key {
					if index != -1 {
						return diagnosticError("duplicate canonical environment variable")
					}
					index = j
				}
			}
			if previous, owned := ledger.Applied[container.Name][key]; owned {
				if index < 0 || !reflect.DeepEqual(container.Env[index], previous) {
					return diagnosticError("owned canonical identity environment changed")
				}
			} else {
				var before *corev1.EnvVar
				if index >= 0 {
					copy := container.Env[index]
					before = &copy
				}
				ledger.Before[container.Name][key] = before
			}
			next := corev1.EnvVar{Name: key, Value: value}
			if index >= 0 {
				container.Env[index] = next
			} else {
				container.Env = append(container.Env, next)
			}
			ledger.Applied[container.Name][key] = next
		}
	}
	raw, _ := json.Marshal(ledger)
	if dep.Spec.Template.Annotations == nil {
		dep.Spec.Template.Annotations = map[string]string{}
	}
	dep.Spec.Template.Annotations[identityEnvironmentAnnotation] = string(raw)
	return nil
}
func validateCanonicalAdmission(pod corev1.Pod, dep appsv1.Deployment, identity reconciler.WorkloadIdentity, mas string) error {
	actualSA, expectedSA := pod.Spec.ServiceAccountName, dep.Spec.Template.Spec.ServiceAccountName
	if actualSA == "" {
		actualSA = "default"
	}
	if expectedSA == "" {
		expectedSA = "default"
	}
	if actualSA != expectedSA {
		return fmt.Errorf("admitted ServiceAccount differs from the protected template")
	}
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		return fmt.Errorf("automatic service account token mount is not protected")
	}
	expected := dep.DeepCopy()
	if err := patchCanonicalEnvironment(expected, identity, mas); err != nil {
		return err
	}
	for _, app := range expected.Spec.Template.Spec.Containers {
		if app.Name == "istio-proxy" {
			continue
		}
		found := false
		for _, actual := range pod.Spec.Containers {
			if actual.Name != app.Name {
				continue
			}
			found = true
			for _, wanted := range app.Env {
				if wanted.Name != "MAS_ID" && wanted.Name != "WORKSPACE" && wanted.Name != "AGENT_ID" && wanted.Name != "MCP_SERVER_ID" {
					continue
				}
				matched := false
				count := 0
				for _, item := range actual.Env {
					if item.Name == wanted.Name {
						count++
						if reflect.DeepEqual(item, wanted) {
							matched = true
						}
					}
				}
				if !matched || count != 1 {
					return fmt.Errorf("admitted canonical identity differs from template")
				}
			}
		}
		if !found {
			return fmt.Errorf("admitted application is absent")
		}
	}
	return nil
}

func (r *Reconciler) ensureCanonicalRuntimeAccess(ctx context.Context, dep *appsv1.Deployment, binding string) error {
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" || sa == "default" {
		return diagnosticError("canonical adoption requires a dedicated non-default ServiceAccount")
	}
	deps := &appsv1.DeploymentList{}
	if err := r.List(ctx, deps, client.InNamespace(dep.Namespace)); err != nil {
		return err
	}
	for _, other := range deps.Items {
		if other.Name != dep.Name && other.Spec.Template.Spec.ServiceAccountName == sa {
			return diagnosticError("canonical runtime ServiceAccount is shared by another workload")
		}
	}
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: binding + "-runtime", Namespace: dep.Namespace, Labels: map[string]string{ownerLabel: binding}}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{BindingGVK.Group}, Resources: []string{"mediationbindings"}, ResourceNames: []string{binding}, Verbs: []string{"get"}}}}
	roleBinding := &rbacv1.RoleBinding{ObjectMeta: role.ObjectMeta, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: sa, Namespace: dep.Namespace}}}
	for _, desired := range []client.Object{role, roleBinding} {
		existing := desired.DeepCopyObject().(client.Object)
		err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
		if apierrors.IsNotFound(err) {
			if err := r.Create(ctx, desired); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if existing.GetLabels()[ownerLabel] != binding {
			return diagnosticError("runtime access resource ownership conflict")
		}
		base := existing.DeepCopyObject().(client.Object)
		switch value := existing.(type) {
		case *rbacv1.Role:
			value.Rules = role.Rules
		case *rbacv1.RoleBinding:
			if value.RoleRef != roleBinding.RoleRef {
				return diagnosticError("runtime RoleBinding target changed")
			}
			value.Subjects = roleBinding.Subjects
		}
		if !reflect.DeepEqual(existing, base) {
			if err := r.Patch(ctx, existing, client.MergeFrom(base)); err != nil {
				return err
			}
		}
	}
	return nil
}

func patchCanonicalRuntimeTemplate(dep *appsv1.Deployment) error {
	disabled := false
	dep.Spec.Template.Spec.AutomountServiceAccountToken = &disabled
	return nil
}
func (r *Reconciler) autoInboundApprovals(ctx context.Context, dep *appsv1.Deployment, b *unstructured.Unstructured, cfgHash string) (map[string][]string, error) {
	guardImage, err := r.canonicalGuardImage(ctx, dep)
	if err != nil {
		return nil, err
	}
	result := map[string][]string{}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels{ownerLabel: b.GetName()}); err != nil {
		return nil, err
	}
	for _, pod := range pods.Items {
		if pod.DeletionTimestamp != nil || !canonicalPodReady(pod) || pod.Annotations[hashAnnotation] != cfgHash || !matchDeploymentSelector(dep, pod) || r.validateLocalPodOwner(ctx, pod, dep) != nil || validateCanonicalPodProtection(pod, dep, guardImage) != nil || validateAdmittedLocalArtifacts(pod, dep, r.Config.Release) != nil || validateCanonicalAdmission(pod, *dep, r.canonical.members[dep.Name], r.canonical.ids.MASID) != nil || r.Probe == nil {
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

func (r *Reconciler) canonicalRequestsForObject(ctx context.Context, object client.Object) []ctrl.Request {
	configs := &corev1.ConfigMapList{}
	if err := r.List(ctx, configs, client.InNamespace(r.Config.Namespace), client.MatchingLabels{IdentityConfigLabel: "true"}); err != nil {
		return nil
	}
	var requests []ctrl.Request
	seen := map[string]bool{}
	enqueue := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			requests = append(requests, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: identityRequestPrefix + name}})
		}
	}
	for _, config := range configs.Items {
		if object.GetNamespace() == r.Config.Namespace || config.Data["namespace"] == object.GetNamespace() {
			enqueue(config.Name)
		}
	}
	// A deleted identity ConfigMap cannot route the subsequent Deployment/Pod
	// deletion events. Retained bindings must keep their retirement queue alive.
	if contains(r.Config.WorkloadNamespaces, object.GetNamespace()) {
		bindings := &unstructured.UnstructuredList{}
		bindings.SetGroupVersionKind(BindingGVK.GroupVersion().WithKind("MediationBindingList"))
		if err := r.List(ctx, bindings, client.InNamespace(object.GetNamespace())); err != nil {
			return requests
		}
		for _, binding := range bindings.Items {
			enqueue(binding.GetAnnotations()[canonicalSourceAnnotation])
		}
	}
	return requests
}

func (r *Reconciler) pendingCanonicalBinding(ctx context.Context, mas *unstructured.Unstructured, workload, reason string) error {
	b := Object(BindingGVK, mas.GetNamespace(), BindingName(mas.GetName(), workload))
	err := r.Get(ctx, client.ObjectKeyFromObject(b), b)
	if apierrors.IsNotFound(err) {
		b.Object["spec"] = map[string]interface{}{"masName": mas.GetName(), "masUID": string(mas.GetUID()), "masID": r.canonical.ids.MASID, "workloadName": workload, "deploymentUID": "", "profileName": r.canonical.source.Name, "configurationHash": "", "identityRevision": r.canonical.revision}
		b.SetAnnotations(map[string]string{canonicalSourceAnnotation: r.canonical.source.Name})
		b.SetFinalizers([]string{finalizer})
		if err := r.Create(ctx, b); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := r.fail(ctx, b, reason); err != nil {
		return err
	}
	return r.writeCanonicalGrant(ctx, b, nil, true, "Pending")
}

func canonicalPodReady(pod corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

func (r *Reconciler) reportIdentity(ctx context.Context, source *corev1.ConfigMap, phase, reason string) error {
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

func (r *Reconciler) canonicalGuardImage(ctx context.Context, dep *appsv1.Deployment) (string, error) {
	if r.canonical.members[dep.Name].Kind != reconciler.MCPResource {
		return "", nil
	}
	integration, err := r.mcpLoopbackIntegration(ctx, dep)
	if err != nil {
		return "", err
	}
	if integration == nil {
		return "", nil
	}
	return integration.GuardImage, nil
}
