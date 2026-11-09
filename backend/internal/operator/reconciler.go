// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"reflect"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlbuilder "sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
)

type Probe interface {
	Check(context.Context, corev1.Pod, Release) (bool, bool, error)
}
type Reconciler struct {
	client.Client
	canonical         *canonicalContext
	Config            Config
	Probe             Probe
	Recorder          record.EventRecorder
	releaseError      error
	indexedReader     client.Reader
	observationReader client.Reader
}

func (r *Reconciler) SetupWithManager(manager ctrl.Manager) error {
	if r.Config.Installation == "" || r.Config.Namespace == "" || len(r.Config.WorkloadNamespaces) == 0 {
		return diagnosticError("installation, operator namespace and workload namespace scopes are required")
	}
	{
		r.indexedReader = manager.GetCache()
		r.observationReader = manager.GetAPIReader()
		enqueue := handler.EnqueueRequestsFromMapFunc(r.requestsForObject)
		builder := ctrl.NewControllerManagedBy(manager).For(&corev1.ConfigMap{}).Watches(&corev1.ConfigMap{}, enqueue)
		builder = builder.Watches(Object(BindingGVK, "", ""), enqueue, ctrlbuilder.WithPredicates(bindingWatchPredicate()))
		for _, object := range []client.Object{&appsv1.Deployment{}, &appsv1.ReplicaSet{}, &corev1.Service{}, &discoveryv1.EndpointSlice{}, &corev1.Secret{}, &corev1.Pod{}} {
			builder = builder.Watches(object, enqueue)
		}
		for _, gvk := range resourceGVKs {
			if _, err := manager.GetRESTMapper().RESTMapping(gvk.GroupKind(), gvk.Version); err != nil {
				if meta.IsNoMatchError(err) {
					continue
				}
				return err
			}
			builder = builder.Watches(Object(gvk, "", ""), enqueue)
		}
		return builder.Complete(r)
	}

}

func (r *Reconciler) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	// Keep the selected release local to this request: the cache can deliver a
	// new bundle while another workload is being reconciled.
	if r.Config.ReleaseBundleConfigMap != "" {
		local := *r
		local.Config.Release = Release{}
		local.releaseError = nil
		bundle := &corev1.ConfigMap{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.ReleaseBundleConfigMap}, bundle); err == nil {
			local.Config.Release, local.releaseError = parseRelease(bundle.Data["bundle.json"])
		} else if apierrors.IsNotFound(err) {
			local.releaseError = diagnosticError("selected release bundle ConfigMap is missing")
		} else {
			local.releaseError = diagnosticError("selected release bundle ConfigMap could not be read")
		}
		r = &local
	}
	if r.Config.Installation == "" {
		return ctrl.Result{}, diagnosticError("canonical installation identity is required")
	}
	if request.Namespace != r.Config.Namespace {
		return ctrl.Result{}, nil
	}
	return r.reconcileIdentity(ctx, strings.TrimPrefix(request.Name, identityRequestPrefix))
}

func (r *Reconciler) adopt(ctx context.Context, mas *unstructured.Unstructured, workload string) error {
	if r.canonical == nil {
		return diagnosticError("controller-generated canonical configuration is required")
	}
	name := BindingName(mas.GetName(), workload)
	b := Object(BindingGVK, mas.GetNamespace(), name)
	err := r.Get(ctx, client.ObjectKeyFromObject(b), b)
	if apierrors.IsNotFound(err) {
		existing := &appsv1.Deployment{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: mas.GetNamespace(), Name: workload}, existing); err == nil && (existing.Spec.Template.Labels[ownerLabel] != "" || existing.Spec.Template.Annotations[ownershipAnnotation] != "") {
			return diagnosticError("durable canonical binding state is missing; recovery is required")
		}
		b.Object["spec"] = map[string]interface{}{"masName": mas.GetName(), "masUID": string(mas.GetUID()), "workloadName": workload, "deploymentUID": "", "profileName": "", "configurationHash": ""}
		b.SetFinalizers([]string{finalizer})
		if err := r.Create(ctx, b); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if r.canonical != nil {
		previousOwner, _, _ := unstructured.NestedString(b.Object, "spec", "masUID")
		if previousOwner != "" && previousOwner != string(mas.GetUID()) {
			if err := r.writeCanonicalGrant(ctx, b, nil, true, "Updating"); err != nil {
				return err
			}
		}
		base := b.DeepCopy()
		_ = unstructured.SetNestedField(b.Object, string(mas.GetUID()), "spec", "masUID")
		annotations := b.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[canonicalSourceAnnotation] = r.canonical.source.Name
		b.SetAnnotations(annotations)
		_ = unstructured.SetNestedField(b.Object, r.canonical.revision, "spec", "identityRevision")
		_ = unstructured.SetNestedField(b.Object, r.canonical.ids.MASID, "spec", "masID")
		if !reflect.DeepEqual(base.Object, b.Object) {
			if err := r.Patch(ctx, b, client.MergeFrom(base)); err != nil {
				return err
			}
		}
	}
	if condition(b, "DeAdopted") == "True" {
		return nil
	}
	if uid, _, _ := unstructured.NestedString(b.Object, "spec", "masUID"); uid != string(mas.GetUID()) {
		return r.fail(ctx, b, "MASUIDChanged")
	}
	if r.releaseError != nil {
		return r.fail(ctx, b, "InvalidRelease", r.releaseError)
	}
	if err := r.Config.Validate(); err != nil {
		return r.fail(ctx, b, "InvalidRelease", err)
	}
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: mas.GetNamespace(), Name: workload}, dep); err != nil {
		if apierrors.IsNotFound(err) {
			return r.fail(ctx, b, "DeploymentMissing")
		}
		return err
	}
	if dep.UID == "" || dep.DeletionTimestamp != nil {
		return r.fail(ctx, b, "DeploymentOwnerUnavailable")
	}
	if uid, _, _ := unstructured.NestedString(b.Object, "spec", "deploymentUID"); uid != "" && uid != string(dep.UID) {
		// The protected declaration selects this exact owner reference. Revoke
		// its previous physical grants before staging the new UID; template and
		// Pod provenance checks still have to qualify the replacement in full.
		if err := r.writeCanonicalGrant(ctx, b, nil, true, "Updating"); err != nil {
			return err
		}
	}
	if err := r.validateSelector(ctx, dep); err != nil {
		return r.fail(ctx, b, "AmbiguousSelector")
	}
	profileName := r.canonical.source.Name
	profile := &corev1.ConfigMap{Data: map[string]string{workload + ".sidecar-spec.yaml": r.canonical.profiles[workload], workload + ".journal-secret": r.canonical.source.Data["journal-secret"], workload + ".journal-writer-uri-san": r.canonical.source.Data["journal-writer-uri-san"]}}
	for _, field := range []string{"journal-secret", "journal-writer-uri-san"} {
		if value := r.canonical.source.Data[workload+"."+field]; value != "" {
			profile.Data[workload+"."+field] = value
		}
	}
	raw := profile.Data[workload+".sidecar-spec.yaml"]
	parsedProfile, err := parseCanonicalProfile(raw, r.canonical.ids.MASID, r.Config.AllowInsecureDevelopment)
	if err != nil {
		return r.fail(ctx, b, "InvalidGeneratedProfile", err)
	}
	localIdentity, localErr := parsedLocalRouteIdentity(parsedProfile)
	if localErr != nil {
		return r.fail(ctx, b, "InvalidLocalIdentity")
	}
	var localBinding *envoy.LocalWorkloadBinding
	if localIdentity != nil {
		localBinding = &envoy.LocalWorkloadBinding{BindingUID: string(b.GetUID()), Identity: *localIdentity, Pods: map[string][]string{}}
	}

	values := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, values); err != nil {
		return r.fail(ctx, b, "RuntimeMissing")
	}
	if r.canonical != nil {
		if values.Data == nil {
			values.Data = map[string]string{}
		}
		values.Data["IOC_KUBERNETES_ACTIVATION"] = "true"
		if r.canonical.members[workload].Kind == reconciler.MCPResource {
			integration, err := r.mcpLoopbackIntegration(ctx, dep)
			if err != nil {
				return r.fail(ctx, b, "InvalidMCPLoopbackIntegration", err)
			}
			if integration != nil {
				values.Data["IOC_MCP_LOOPBACK_GUARD"] = integration.GuardImage
			}
		}
	}
	if err := validateParsedProfileRuntime(parsedProfile, values.Data, r.Config.AllowInsecureDevelopment); err != nil {
		return r.fail(ctx, b, "InvalidRuntime")
	}
	secretName := profile.Data[workload+".journal-secret"]
	secretVersion := ""
	credentialExpiry := time.Time{}
	if values.Data["AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL"] != "true" {
		if !safeName(secretName) {
			return r.fail(ctx, b, "JournalSecretMissing")
		}
		secret := &corev1.Secret{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: mas.GetNamespace(), Name: secretName}, secret); err != nil {
			return r.fail(ctx, b, "JournalSecretMissing")
		}
		if err := validateJournalSecret(secret, profile.Data[workload+".journal-writer-uri-san"], values.Data["AUDIT_JOURNAL_WRITER_IDENTITIES"]); err != nil {
			return r.fail(ctx, b, "InvalidJournalIdentity")
		}
		secretVersion = secret.ResourceVersion
		if block, _ := pem.Decode(secret.Data["tls.crt"]); block != nil {
			if leaf, err := x509.ParseCertificate(block.Bytes); err == nil {
				credentialExpiry = leaf.NotAfter
			}
		}
		for key, path := range map[string]string{"AUDIT_JOURNAL_TLS_CA_FILE": "/etc/sidecar/journal/ca.crt", "AUDIT_JOURNAL_TLS_CERT_FILE": "/etc/sidecar/journal/tls.crt", "AUDIT_JOURNAL_TLS_KEY_FILE": "/etc/sidecar/journal/tls.key"} {
			if values.Data[key] != path {
				return r.fail(ctx, b, "InvalidJournalMount")
			}
		}
	} else {
		secretName = ""
	}
	hashProfile := raw
	if r.canonical != nil {
		hashProfile = string(r.canonical.source.UID) + "\x00" + r.canonical.revision + "\x00" + string(dep.UID) + "\x00" + raw
	}
	cfgHash := configurationHash(hashProfile, values.Data, r.Config.Release, secretVersion)
	if localBinding != nil && len(localBinding.Pods) > 0 && localBinding.ConfigurationHash != cfgHash {
		return r.fail(ctx, b, "LocalApprovalHashMismatch")
	}

	base := dep.DeepCopy()
	if r.canonical != nil {
		previous, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
		if previous != "" && previous != cfgHash {
			if err := r.writeCanonicalGrant(ctx, b, nil, true, "Updating"); err != nil {
				return err
			}
		}
		if err := r.ensureCanonicalRuntimeAccess(ctx, dep, name); err != nil {
			return r.fail(ctx, b, "RuntimeAccessConflict", err)
		}
		if err := patchCanonicalEnvironment(dep, r.canonical.members[workload], r.canonical.ids.MASID); err != nil {
			return r.fail(ctx, b, "IdentityOwnershipConflict", err)
		}
	}
	if err := patchTemplate(dep, name, cfgHash, name+"-profile", secretName, r.Config.Release, values.Data); err != nil {
		return r.fail(ctx, b, "OwnershipConflict")
	}
	if r.canonical != nil {
		if err := patchCanonicalRuntimeTemplate(dep); err != nil {
			return r.fail(ctx, b, "RuntimeProjectionConflict", err)
		}
		if localIdentity != nil {
			localBinding, err = r.autoLocalApprovals(ctx, dep, b, *localIdentity, cfgHash)
			if err != nil {
				return r.fail(ctx, b, "IncompletePodObservation")
			}
		}
	}
	if err := r.rejectConflictingIstioSelectors(ctx, dep, name); err != nil {
		return r.fail(ctx, b, "IstioSelectorConflict")
	}
	// Persist cleanup authorization before the first external mutation. Resource
	// creation or the workload patch can fail independently of binding updates.
	before := b.DeepCopy()
	_ = unstructured.SetNestedField(b.Object, string(dep.UID), "spec", "deploymentUID")
	_ = unstructured.SetNestedField(b.Object, profileName, "spec", "profileName")
	_ = unstructured.SetNestedField(b.Object, cfgHash, "spec", "configurationHash")
	if !reflect.DeepEqual(before.Object, b.Object) {
		if err := r.Patch(ctx, b, client.MergeFrom(before)); err != nil {
			return err
		}
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name + "-profile", Namespace: dep.Namespace, Labels: map[string]string{ownerLabel: name}}, Data: map[string]string{"sidecar-spec.yaml": raw}}
	if localBinding != nil {
		localBinding.ConfigurationHash = cfgHash
		rendered, _ := json.Marshal(localBinding)
		cm.Data["local-workload.json"] = string(rendered)
	}

	if r.canonical != nil {
		activation := runtimegate.KubernetesConfig{Namespace: dep.Namespace, Binding: name, BindingUID: string(b.GetUID()), Epoch: r.Config.Installation + ":" + string(b.GetUID()), Generation: cfgHash, PodUIDPath: "/etc/sidecar/pod/uid", TokenPath: "/etc/sidecar/api/token", CAPath: "/etc/sidecar/api/ca.crt"}
		raw, _ := json.Marshal(activation)
		cm.Data["activation-kubernetes.json"] = string(raw)
		if image := values.Data["IOC_MCP_LOOPBACK_GUARD"]; image != "" {
			raw, _ := json.Marshal(mcpLoopback{GuardImage: image, ListenerPort: 8002, BackendPort: 8001})
			cm.Data["mcp-loopback.json"] = string(raw)
		}
	}
	if err := r.upsert(ctx, cm, name); err != nil {
		return r.fail(ctx, b, "ResourceConflict")
	}
	resourceConfig := r.Config
	resourceConfig.ProfileSHA256 = hash([]byte(raw))
	if r.canonical != nil {
		resourceConfig.RuntimeActivation = &runtimegate.KubernetesConfig{Namespace: dep.Namespace, Binding: name, BindingUID: string(b.GetUID()), Epoch: r.Config.Installation + ":" + string(b.GetUID()), Generation: cfgHash, PodUIDPath: "/etc/sidecar/pod/uid", TokenPath: "/etc/sidecar/api/token", CAPath: "/etc/sidecar/api/ca.crt"}
	}
	for _, object := range desiredResources(dep.Namespace, name, values.Data, resourceConfig, requiresInboundTLS(parsedProfile)) {
		if err := r.upsert(ctx, object, name); err != nil {
			return r.fail(ctx, b, "IstioResourceFailure")
		}
	}
	if !reflect.DeepEqual(base.Spec, dep.Spec) {
		if err := r.Patch(ctx, dep, client.MergeFrom(base)); err != nil {
			return err
		}
	}
	statuses := map[string]bool{"ProfileResolved": true, "DeploymentPatched": true, "ProxyReady": false, "JournalReachable": false, "Qualified": false}
	reason := "AwaitingProxyQualification"
	ready, journal, probeErr := r.qualify(ctx, dep, name, cfgHash)
	statuses["ProxyReady"] = ready
	statuses["JournalReachable"] = journal
	participantsReady, participantErr := r.qualifyRouteParticipants(ctx, workload, parsedProfile)
	if participantErr != nil {
		participantsReady = false
	}
	statuses["Qualified"] = ready && probeErr == nil && participantsReady
	if !participantsReady {
		reason = "AwaitingParticipantQualification"
	}
	if r.canonical != nil && len(r.canonical.unsupported[workload]) > 0 {
		statuses["Qualified"] = false
		reason = "PartialUnsupportedCoverage"
	}
	if statuses["Qualified"] {
		reason = "VerifiedProxyGeneration"
	}
	if err := r.status(ctx, b, statuses, reason); err != nil {
		return err
	}
	if r.canonical != nil {
		pods := map[string][]string{}
		if localBinding != nil {
			pods = localBinding.Pods
		} else {
			pods, err = r.autoInboundApprovals(ctx, dep, b, cfgHash)
			if err != nil {
				return err
			}
		}
		if !participantsReady {
			pods = map[string][]string{}
		}
		phase := "Prepared"
		if statuses["Qualified"] {
			phase = "Active"
		}
		return r.writeCanonicalGrant(ctx, b, pods, len(pods) == 0, phase, credentialExpiry)
	}
	return nil
}

func (r *Reconciler) fail(ctx context.Context, b *unstructured.Unstructured, reason string, diagnostics ...error) error {
	message := reason
	for _, err := range diagnostics {
		var safe diagnosticError
		if errors.As(err, &safe) {
			message += ": " + safe.Error()
		}
	}
	failures.WithLabelValues(reason).Inc()
	if r.Recorder != nil && condition(b, "Qualified") != "False" {
		r.Recorder.Event(b, corev1.EventTypeWarning, reason, "Workload mediation is not qualified: "+message)
	}
	return r.statusWithMessage(ctx, b, map[string]bool{"ProfileResolved": false, "DeploymentPatched": false, "ProxyReady": false, "JournalReachable": false, "Qualified": false}, reason, message)
}
func (r *Reconciler) status(ctx context.Context, b *unstructured.Unstructured, values map[string]bool, reason string) error {
	return r.statusWithMessage(ctx, b, values, reason, reason)
}

func (r *Reconciler) statusWithMessage(ctx context.Context, b *unstructured.Unstructured, values map[string]bool, reason, message string) error {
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
func (r *Reconciler) validateSelector(ctx context.Context, dep *appsv1.Deployment) error {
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
func (r *Reconciler) rejectConflictingIstioSelectors(ctx context.Context, dep *appsv1.Deployment, binding string) error {
	for _, gvk := range resourceGVKs {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := r.List(ctx, list, client.InNamespace(dep.Namespace)); err != nil {
			return err
		}
		for _, object := range list.Items {
			if object.GetLabels()[ownerLabel] == binding {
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
func (r *Reconciler) upsert(ctx context.Context, desired client.Object, binding string) error {
	existing := desired.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if existing.GetLabels()[ownerLabel] != binding {
		return fmt.Errorf("resource ownership collision")
	}
	before := existing.DeepCopyObject().(client.Object)
	switch target := existing.(type) {
	case *corev1.ConfigMap:
		if target.Data == nil {
			target.Data = map[string]string{}
		}
		target.Data["sidecar-spec.yaml"] = desired.(*corev1.ConfigMap).Data["sidecar-spec.yaml"]
		if value, present := desired.(*corev1.ConfigMap).Data["mcp-loopback.json"]; present {
			target.Data["mcp-loopback.json"] = value
		} else {
			delete(target.Data, "mcp-loopback.json")
		}
		if value, present := desired.(*corev1.ConfigMap).Data["activation-kubernetes.json"]; present {
			target.Data["activation-kubernetes.json"] = value
		} else {
			delete(target.Data, "activation-kubernetes.json")
		}
		if value, present := desired.(*corev1.ConfigMap).Data["local-workload.json"]; present {
			target.Data["local-workload.json"] = value
		} else {
			delete(target.Data, "local-workload.json")
		}
	case *unstructured.Unstructured:
		target.Object["spec"] = desired.(*unstructured.Unstructured).Object["spec"]
	}
	if reflect.DeepEqual(existing, before) {
		return nil
	}
	return r.Patch(ctx, existing, client.MergeFrom(before))
}

func (r *Reconciler) qualify(ctx context.Context, dep *appsv1.Deployment, binding, cfgHash string) (bool, bool, error) {
	desired := int32(1)
	if dep.Spec.Replicas != nil {
		desired = *dep.Spec.Replicas
	}
	if desired <= 0 || dep.Status.ObservedGeneration < dep.Generation || dep.Status.Replicas != desired || dep.Status.UpdatedReplicas != desired || dep.Status.ReadyReplicas != desired || (dep.Status.TerminatingReplicas != nil && *dep.Status.TerminatingReplicas != 0) {
		return false, false, nil
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels{ownerLabel: binding}); err != nil {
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
	allJournal := true
	for _, pod := range pods.Items {
		if localEnabled && len(local.Pods[string(pod.UID)]) == 0 {
			return false, false, nil
		}
		if pod.DeletionTimestamp != nil || pod.Annotations[hashAnnotation] != cfgHash {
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
		proxy, journal, err := r.Probe.Check(ctx, pod, r.Config.Release)
		if err != nil || !proxy {
			return proxy, journal, err
		}
		allJournal = allJournal && journal
	}
	return true, allJournal, nil
}
