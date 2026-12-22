// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	statusreport "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/status"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	state "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/state"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

const openShellSourceAnnotation = "ioc.cisco.com/openshell-source"

func (r *Reconciler) openShellKubeBinding(ctx context.Context, source *corev1.ConfigMap) (*unstructured.Unstructured, error) {
	name := "ioc-openshell-" + hash([]byte(r.Config.Installation + "|" + source.Data["namespace"] + "|" + source.Name))[:18]
	b := Object(BindingGVK, source.Data["namespace"], name)
	err := r.Get(ctx, client.ObjectKeyFromObject(b), b)
	if apierrors.IsNotFound(err) {
		b.SetLabels(map[string]string{ownerLabel: name})
		b.SetAnnotations(map[string]string{canonicalSourceAnnotation: source.Name, openShellSourceAnnotation: "true", kube.InstallationAnnotation: kube.InstallationOwner(r.Config)})
		b.SetFinalizers([]string{finalizer})
		b.Object["spec"] = map[string]any{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "pending"}
		return b, r.Create(ctx, b)
	}
	if err != nil {
		return nil, err
	}
	if !kube.OwnedByInstallation(b, r.Config) || b.GetDeletionTimestamp() != nil || b.GetLabels()[ownerLabel] != name || b.GetAnnotations()[canonicalSourceAnnotation] != source.Name || b.GetAnnotations()[openShellSourceAnnotation] != "true" {
		return nil, errors.New("OpenShell binding ownership differs")
	}
	return b, nil
}

func (r *Reconciler) reconcileCanonicalOpenShell(ctx context.Context, source *corev1.ConfigMap, ids reconciler.IdentityConfig) (ctrl.Result, error) {
	pending := func(reason string) (ctrl.Result, error) {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, r.suspendCanonical(ctx, source.Name, reason)
	}
	if len(ids.Workloads) == 0 {
		return ctrl.Result{}, r.retireCanonical(ctx, source.Name, nil)
	}
	runtime := &corev1.ConfigMap{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		return pending("OpenShellRuntimePrerequisitesUnavailable")
	}
	if runtime.Data["OPENSHELL_CNI_QUALIFIED"] != "true" {
		return pending("OpenShellRuntimePrerequisitesUnavailable")
	}
	for _, key := range []string{"OPENSHELL_GATEWAY_IMAGE", "OPENSHELL_SANDBOX_IMAGE", "OPENSHELL_SUPERVISOR_IMAGE", "OPENSHELL_CLIENT_IMAGE", "OPENSHELL_MIDDLEWARE_IMAGE"} {
		if !digestImage.MatchString(runtime.Data[key]) {
			return pending("OpenShellRequiresQualifiedImmutableImages")
		}
	}
	if runtime.Data["CF_ENFORCEMENT_ALLOW_PLAINTEXT"] == "true" && !r.Config.AllowInsecureDevelopment {
		return pending("InsecureOpenShellRuntimeRequiresDevelopmentPolicy")
	}
	if runtime.Data["ENFORCEMENT_FAILURE_POSTURE"] != "" && runtime.Data["ENFORCEMENT_FAILURE_POSTURE"] != "fail_closed" {
		return pending("OpenShellRequiresFailClosed")
	}
	if err := nativeopenshell.ValidateTimeouts(runtime.Data); err != nil {
		return pending("InvalidOpenShellTimeouts")
	}
	b, err := r.openShellKubeBinding(ctx, source)
	if err != nil {
		return pending("OpenShellBindingOwnershipConflict")
	}
	if b.GetUID() == "" {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	plan, err := r.openShellTopology().Build(ctx, source, ids, runtime.Data, b.GetName())
	if err != nil {
		return pending("IncompleteOrUnsupportedOpenShellTopology")
	}
	identityRevision, err := ids.Revision()
	if err != nil {
		return pending("InvalidCanonicalIdentity")
	}
	prior, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
	priorRevision, _, _ := unstructured.NestedString(b.Object, "spec", "identityRevision")
	sourceUID, _, _ := unstructured.NestedString(b.Object, "spec", "masUID")
	receipt, exists, err := state.ReadReceipt(ctx, r, b)
	if err != nil {
		return pending("OpenShellReceiptRecoveryRequired")
	}
	if prior != plan.Generation || priorRevision != identityRevision || sourceUID != string(source.UID) || receipt.Retiring {
		if err := r.activation().Write(ctx, b, nil, true, "Updating"); err != nil {
			return ctrl.Result{}, err
		}
		if exists && len(receipt.Sandboxes) > 0 {
			complete, err := r.openShellRuntime().RetireSandboxes(ctx, b, receipt, runtime.Data)
			if err != nil {
				return pending("OpenShellRetirementPending")
			}
			if !complete {
				return ctrl.Result{RequeueAfter: time.Second}, nil
			}
		}
		before := b.DeepCopy()
		_ = unstructured.SetNestedField(b.Object, plan.Generation, "spec", "configurationHash")
		_ = unstructured.SetNestedField(b.Object, string(source.UID), "spec", "masUID")
		_ = unstructured.SetNestedField(b.Object, string(source.UID), "spec", "deploymentUID")
		_ = unstructured.SetNestedField(b.Object, ids.MASID, "spec", "masID")
		_ = unstructured.SetNestedField(b.Object, identityRevision, "spec", "identityRevision")
		if err := r.Patch(ctx, b, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, err
		}
		receipt = newOpenShellNativeReceipt(b, plan)
		if err := state.SaveReceipt(ctx, r, b, receipt); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: time.Millisecond}, nil
	}
	if !exists {
		receipt = newOpenShellNativeReceipt(b, plan)
		if err := state.SaveReceipt(ctx, r, b, receipt); err != nil {
			return ctrl.Result{}, err
		}
	}
	if receipt.Generation != plan.Generation || receipt.Owner != openShellNativeOwner(b) {
		return pending("OpenShellReceiptRecoveryRequired")
	}
	// Selection can return to the same generation after full owner-requested
	// retirement. Retain trust/provenance, but restore the declared empty-ID slots
	// so native inventory recovery and creation can run again.
	if len(receipt.Sandboxes) == 0 {
		receipt = newOpenShellNativeReceipt(b, plan)
		if err := state.SaveReceipt(ctx, r, b, receipt); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: time.Millisecond}, nil
	}
	material, err := r.openShellRuntime().Material(ctx, b)
	if err != nil {
		return pending("OpenShellInstallationTrustUnavailable")
	}
	registry := r.openShellNativeRegistry(b, plan, receipt)
	raw, _ := json.Marshal(receipt)
	if !openShellNativeComplete(receipt) {
		initial := receipt
		initial.Sandboxes = map[string]openShellNativeBinding{}
		initial.Tunnels = map[string]reconciler.OpenShellTunnel{}
		raw, _ = json.Marshal(initial)
	}
	if err := r.openShellRuntime().EnsureResources(ctx, b, plan, material, runtime.Data, registry, raw); err != nil {
		return pending("OpenShellGeneratedResourcesUnavailable")
	}
	if err := r.openShellRuntime().EnsureGatewayIngress(ctx, b.GetNamespace(), b.GetName()); err != nil {
		return ctrl.Result{}, err
	}
	administrative, ready, err := r.openShellRuntime().AdministrativePod(ctx, b, runtime.Data)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return ctrl.Result{RequeueAfter: time.Second}, r.activation().Write(ctx, b, nil, true, "Prepared")
	}
	info, err := r.openShellNative().Command(ctx, administrative, b.GetName(), 5*time.Second, nil, nil, "gateway", "info", "--output", "json")
	if err != nil || validateOpenShellKubernetesGateway(info) != nil {
		return pending("PinnedOpenShellKubernetesDriverUnavailable")
	}
	if err := r.openShellRuntime().StopOriginals(ctx, b, plan); err != nil {
		return pending("OpenShellOriginalOwnershipConflict")
	}
	absent, err := r.openShellRuntime().OriginalsAbsent(ctx, plan)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !absent {
		return ctrl.Result{RequeueAfter: time.Second}, r.activation().Write(ctx, b, nil, true, "Prepared")
	}
	inventory, err := r.openShellNative().Inventory(ctx, administrative, b.GetName(), receipt.Owner)
	if err != nil {
		return pending("OpenShellNativeInventoryUnavailable")
	}
	if err := r.recoverOpenShellNativeInventory(receipt, inventory); err != nil {
		return pending("OpenShellNativeInventoryConflict")
	}
	if err := state.SaveReceipt(ctx, r, b, receipt); err != nil {
		return ctrl.Result{}, err
	}
	keys := openShellKeys(receipt.Sandboxes)
	for _, key := range keys {
		bound := receipt.Sandboxes[key]
		if bound.ID != "" {
			continue
		}
		workload, ok := plan.Workloads[bound.Service]
		if !ok {
			return pending("OpenShellReceiptRecoveryRequired")
		}
		deny := reconciler.OpenShellPolicy(nil, nil, "ioc-mediation")
		delete(deny, "network_middlewares")
		policy, _ := json.Marshal(deny)
		args := []string{"sandbox", "create", "--name", bound.Name, "--from", workload.Image, "--policy", "ioc-file://policy.json", "--output", "json", "--detach", "--no-auto-providers", "--restart-policy", "never", "--approval-mode", "manual", "--label", openShellNativeOwnerLabel + "=" + receipt.Owner, "--label", openShellNativeGenerationLabel + "=" + native.GenerationLabelValue(receipt.Generation), "--label", openShellNativeWorkloadLabel + "=" + bound.Service}
		environment := map[string]string{}
		for i, name := range openShellKeys(workload.Environment) {
			alias := "IOC_OPENSHELL_APP_ENV_" + strconv.Itoa(i)
			environment[alias] = workload.Environment[name]
			args = append(args, "--env-from", name+"="+alias)
		}
		args = append(args, "--", "/bin/sh", "-c", `while [ ! -f "$1" ]; do /bin/sleep 0.1; done; shift; exec "$@"`, "ioc-startup", "/tmp/ioc-release-"+plan.Generation)
		args = append(args, workload.Argv...)
		created, err := r.openShellNative().Command(ctx, administrative, b.GetName(), 210*time.Second, map[string][]byte{"policy.json": policy}, environment, args...)
		if err != nil {
			return pending("OpenShellNativeProvisioningPending")
		}
		var status openShellNativeSandbox
		if decodeOpenShellNative(created, &status) != nil {
			return pending("InvalidOpenShellCreateAcknowledgement")
		}
		bound.ID = status.ID
		if status.Owned(bound, receipt.Owner, receipt.Generation) != nil {
			return pending("InvalidOpenShellCreateAcknowledgement")
		}
		receipt.Sandboxes[key] = bound
		if err := state.SaveReceipt(ctx, r, b, receipt); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: time.Millisecond}, nil
	}
	if !openShellNativeComplete(receipt) {
		return pending("OpenShellNativeProvisioningPending")
	}
	// UUID publication changes middleware/client immutable inputs. Reconcile again
	// before installing business policy; old process instances cannot inherit it.
	registry = r.openShellNativeRegistry(b, plan, receipt)
	raw, _ = json.Marshal(receipt)
	if err := r.openShellRuntime().EnsureResources(ctx, b, plan, material, runtime.Data, registry, raw); err != nil {
		return pending("OpenShellUUIDPublicationPending")
	}
	administrative, ready, err = r.openShellRuntime().AdministrativePod(ctx, b, runtime.Data)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return ctrl.Result{RequeueAfter: time.Second}, r.activation().Write(ctx, b, nil, true, "Prepared")
	}
	middleware, ready, err := r.openShellRuntime().ManagedPod(ctx, b, "middleware", runtime.Data["OPENSHELL_MIDDLEWARE_IMAGE"])
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return ctrl.Result{RequeueAfter: time.Second}, r.activation().Write(ctx, b, nil, true, "Prepared")
	}
	for _, key := range keys {
		bound := receipt.Sandboxes[key]
		workload := plan.Workloads[bound.Service]
		status, err := r.openShellNative().Get(ctx, administrative, b.GetName(), bound.Name)
		if err != nil || status.Owned(bound, receipt.Owner, receipt.Generation) != nil {
			return pending("OpenShellSandboxOwnershipUnavailable")
		}
		policy, _ := json.Marshal(reconciler.OpenShellPolicy(workload.Routes, workload.Telemetry, "ioc-mediation"))
		if !reconciler.OpenShellPolicyMatches(policy, status.Policy) {
			if err := r.activation().Write(ctx, b, nil, true, "Updating"); err != nil {
				return ctrl.Result{}, err
			}
			if _, err := r.openShellNative().Command(ctx, administrative, b.GetName(), 10*time.Second, map[string][]byte{"policy.json": policy}, nil, "policy", "set", bound.Name, "--policy", "ioc-file://policy.json"); err != nil {
				return pending("OpenShellPolicyAdmissionPending")
			}
			return ctrl.Result{RequeueAfter: time.Second}, nil
		}
		if openShellNativePolicyReady(status, policy) != nil {
			return pending("OpenShellPolicyAdmissionPending")
		}
		physical, err := (&native.Observer{Reader: r}).Physical(ctx, b.GetNamespace(), b.GetName(), bound, status, workload.Image, runtime.Data["OPENSHELL_SUPERVISOR_IMAGE"])
		if err != nil {
			return pending("OpenShellPhysicalContainmentUnavailable")
		}
		if receipt.Released && (bound.InstanceID != status.MainProcessInstanceID || bound.StartedAt != status.MainProcessStartedAt || bound.Physical != physical) {
			if err := r.activation().Write(ctx, b, nil, true, "Updating"); err != nil {
				return ctrl.Result{}, err
			}
			// Persist retirement before changing client mode; later reconciles must
			// finish deletion before EnsureResources can restore forwarding.
			receipt.Retiring = true
			return ctrl.Result{RequeueAfter: time.Millisecond}, state.SaveReceipt(ctx, r, b, receipt)
		}
	}
	if !receipt.Released {
		groups, err := plan.StartupGroups()
		if err != nil {
			return pending("OpenShellStartupDependenciesUnavailable")
		}
		// Every policy and physical boundary is qualified above before any app
		// starts. Keep the business lease revoked while native MCP discovery
		// dependencies become healthy, then release their dependent processes.
		for _, group := range groups {
			for _, service := range group {
				for _, key := range keys {
					bound := receipt.Sandboxes[key]
					if bound.Service != service {
						continue
					}
					if _, err := r.openShellNative().Command(ctx, administrative, b.GetName(), 5*time.Second, nil, nil, "sandbox", "exec", bound.Name, "--no-tty", "--no-login-shell", "--timeout", "3", "--", "/bin/sh", "-c", `: > "$1"`, "ioc-release", "/tmp/ioc-release-"+plan.Generation); err != nil {
						return pending("OpenShellStartupReleasePending")
					}
				}
			}
			for _, service := range group {
				for _, key := range keys {
					bound := receipt.Sandboxes[key]
					if bound.Service != service {
						continue
					}
					args := []string{"sandbox", "exec", bound.Name, "--no-tty", "--no-login-shell", "--timeout", "2", "--"}
					args = append(args, plan.Workloads[service].Probe...)
					if _, err := r.openShellNative().Command(ctx, administrative, b.GetName(), 3*time.Second, nil, nil, args...); err != nil {
						return pending("OpenShellApplicationReadinessPending")
					}
				}
			}
		}
	}
	for _, key := range keys {
		bound := receipt.Sandboxes[key]
		workload := plan.Workloads[bound.Service]
		args := []string{"sandbox", "exec", bound.Name, "--no-tty", "--no-login-shell", "--timeout", "2", "--"}
		args = append(args, workload.Probe...)
		if _, err := r.openShellNative().Command(ctx, administrative, b.GetName(), 3*time.Second, nil, nil, args...); err != nil {
			return pending("OpenShellApplicationReadinessPending")
		}
		status, err := r.openShellNative().Get(ctx, administrative, b.GetName(), bound.Name)
		if err != nil || status.Owned(bound, receipt.Owner, receipt.Generation) != nil {
			return pending("OpenShellSandboxOwnershipUnavailable")
		}
		physical, err := (&native.Observer{Reader: r}).Physical(ctx, b.GetNamespace(), b.GetName(), bound, status, workload.Image, runtime.Data["OPENSHELL_SUPERVISOR_IMAGE"])
		if err != nil {
			return pending("OpenShellPhysicalContainmentUnavailable")
		}
		bound.InstanceID = status.MainProcessInstanceID
		bound.StartedAt = status.MainProcessStartedAt
		bound.Physical = physical
		receipt.Sandboxes[key] = bound
	}
	if err := r.openShellRuntime().RouteServices(ctx, b, plan); err != nil {
		return pending("OpenShellServiceRoutingPending")
	}
	receipt.Released = true
	if err := state.SaveReceipt(ctx, r, b, receipt); err != nil {
		return ctrl.Result{}, err
	}
	// Recheck logical inputs, but retain the start of this reconciliation as the
	// lease anchor. Reloading configuration cannot refresh older physical evidence;
	// a qualification pass that exceeds the lease must retry, not activate.
	current := &corev1.ConfigMap{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(source), current); err != nil {
		return pending("OpenShellSourceObservationLost")
	}
	if current.UID != source.UID || current.ResourceVersion != source.ResourceVersion {
		return pending("OpenShellSourceChangedDuringQualification")
	}
	freshRuntime := &corev1.ConfigMap{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(runtime), freshRuntime); err != nil || freshRuntime.ResourceVersion != runtime.ResourceVersion {
		return pending("OpenShellRuntimeChangedDuringQualification")
	}
	fresh, err := r.openShellTopology().Build(ctx, current, ids, freshRuntime.Data, b.GetName())
	if err != nil || fresh.Generation != plan.Generation {
		return pending("OpenShellTopologyChangedDuringQualification")
	}
	grant := map[string][]string{string(middleware.UID): openShellKeys(receipt.Sandboxes)}
	if !time.Now().Add(runtimegate.DefaultMaxLease).Before(material.ExpiresAt) {
		return pending("OpenShellTrustRotationRequired")
	}
	if err := r.activation().Write(ctx, b, grant, false, "Active", material.ExpiresAt); err != nil {
		return ctrl.Result{}, err
	}
	mediated := int64(0)
	for _, w := range plan.Workloads {
		for _, route := range w.Routes {
			if !route.Control {
				mediated++
			}
		}
	}
	before := b.DeepCopy()
	_ = unstructured.SetNestedMap(b.Object, map[string]any{"mediated": mediated, "unsupported": []any{}}, "status", "coverage")
	if err := r.Status().Patch(ctx, b, client.MergeFrom(before)); err != nil {
		return ctrl.Result{}, err
	}
	audit := metav1.Condition{Type: "AuditCFNReachable", Status: metav1.ConditionUnknown, Reason: "OpenShellAuditReachabilityNotObserved", Message: "The OpenShell controller does not probe CFN audit reachability."}
	if err := r.reporter().Conditions(ctx, b, map[string]bool{"ProfileResolved": true, "DeploymentPatched": true, "ProxyReady": true, "Qualified": true}, "VerifiedOpenShellKubernetesGeneration", audit); err != nil {
		return ctrl.Result{}, err
	}
	// Schema support is a build capability, not a claim of live CFN reachability.
	if err := r.reporter().Conditions(ctx, b, map[string]bool{"AuditSchemaSupported": true}, "CFNMiddlewareAuditVariantsSupported"); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 5 * time.Second}, statusreport.Identity(ctx, r, source, "Active", "VerifiedOpenShellKubernetesGeneration")
}

func openShellKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func openShellNativeComplete(receipt openShellNativeReceipt) bool {
	if len(receipt.Sandboxes) == 0 {
		return false
	}
	for _, s := range receipt.Sandboxes {
		if !openShellNativeUUID.MatchString(s.ID) {
			return false
		}
	}
	return true
}

func (r *Reconciler) openShellNativeRegistry(b *unstructured.Unstructured, plan openShellKubePlan, receipt openShellNativeReceipt) openshellmiddleware.Config {
	c := openshellmiddleware.Config{GatewayID: b.GetName(), Audience: "urn:ioc:openshell:" + b.GetName(), PublicKeyFile: "/run/openshell-trust/public.pem", Activation: &runtimegate.Reference{Kubernetes: &runtimegate.KubernetesConfig{Namespace: b.GetNamespace(), Binding: b.GetName(), BindingUID: string(b.GetUID()), Epoch: r.Config.Installation + ":" + string(b.GetUID()), Generation: plan.Generation, PodUIDPath: "/var/run/ioc-runtime/pod-uid", TokenPath: "/var/run/ioc-runtime/token", CAPath: "/var/run/ioc-runtime/ca.crt"}}}
	for _, key := range openShellKeys(receipt.Sandboxes) {
		s := receipt.Sandboxes[key]
		if s.ID == "" {
			continue
		}
		w, ok := plan.Workloads[s.Service]
		if !ok {
			continue
		}
		id := w.Identity.AgentID
		if w.Identity.Kind == reconciler.MCPResource {
			id = w.Identity.MCPServerID
		}
		c.Sandboxes = append(c.Sandboxes, openshellmiddleware.Sandbox{WorkloadRef: s.WorkloadRef, ID: s.ID, MASID: plan.MASID, AgentID: id, Routes: w.Routes})
	}
	return c
}

func (r *Reconciler) recoverOpenShellNativeInventory(receipt openShellNativeReceipt, all []openShellNativeSandbox) error {
	seen := map[string]bool{}
	for _, s := range all {
		key := ""
		for k, w := range receipt.Sandboxes {
			if w.Name == s.Name {
				key = k
				break
			}
		}
		if key == "" {
			return errors.New("unrecorded owned sandbox requires recovery")
		}
		want := receipt.Sandboxes[key]
		if want.ID == "" {
			want.ID = s.ID
		}
		if s.Owned(want, receipt.Owner, receipt.Generation) != nil {
			return errors.New("native sandbox inventory ownership conflict")
		}
		seen[want.ID] = true
		receipt.Sandboxes[key] = want
	}
	for _, want := range receipt.Sandboxes {
		if want.ID != "" && !seen[want.ID] {
			return errors.New("recorded native sandbox disappeared")
		}
	}
	return nil
}

func (r *Reconciler) retireCanonicalOpenShell(ctx context.Context, b *unstructured.Unstructured) error {
	if err := r.activation().Write(ctx, b, nil, true, "Retired"); err != nil {
		return err
	}
	receipt, exists, err := state.ReadReceipt(ctx, r, b)
	if err != nil {
		return err
	}
	if exists && len(receipt.Sandboxes) > 0 {
		runtime := &corev1.ConfigMap{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
			return err
		}
		complete, err := r.openShellRuntime().RetireSandboxes(ctx, b, receipt, runtime.Data)
		if err != nil {
			return err
		}
		if !complete {
			return nil
		}
		receipt.Sandboxes = map[string]openShellNativeBinding{}
		receipt.Released = false
		if err := state.SaveReceipt(ctx, r, b, receipt); err != nil {
			return err
		}
	}
	if err := r.reporter().Conditions(ctx, b, map[string]bool{"Qualified": false, "ProxyReady": false}, "OpenShellNativeResourcesRetired"); err != nil {
		return err
	}
	// Retain gateway/PVC/trust/client and the durable receipt for safe recovery.
	// Business leases stay revoked; a later source edit must provision new UUIDs.
	if b.GetDeletionTimestamp() == nil || !contains(b.GetFinalizers(), finalizer) {
		return nil
	}
	before := b.DeepCopy()
	controllerutil.RemoveFinalizer(b, finalizer)
	return r.Patch(ctx, b, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}
