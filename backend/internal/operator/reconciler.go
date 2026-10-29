package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"reflect"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
)

type Probe interface {
	Check(context.Context, corev1.Pod, Release) (bool, bool, error)
}
type Reconciler struct {
	client.Client
	Config        Config
	Probe         Probe
	Recorder      record.EventRecorder
	releaseError  error
	indexedReader client.Reader
}

func (r *Reconciler) SetupWithManager(manager ctrl.Manager) error {
	for _, index := range []struct {
		object  client.Object
		name    string
		extract client.IndexerFunc
	}{
		{Object(MASGVK, "", ""), masWorkloadIndex, masWorkloads},
		{Object(MASGVK, "", ""), masProfileIndex, masProfile},
		{Object(BindingGVK, "", ""), bindingWorkloadIndex, bindingWorkload},
	} {
		if err := manager.GetFieldIndexer().IndexField(context.Background(), index.object, index.name, index.extract); err != nil {
			return err
		}
	}

	// The normal client bypasses the cache for unstructured resources. Custom
	// MAS/binding field indexes exist only on the manager cache, not the API.
	r.indexedReader = manager.GetCache()
	enqueue := handler.EnqueueRequestsFromMapFunc(r.requestsForObject)
	builder := ctrl.NewControllerManagedBy(manager).For(Object(MASGVK, "", ""))
	for _, object := range []client.Object{&appsv1.Deployment{}, &corev1.ConfigMap{}, &corev1.Secret{}, &corev1.Pod{}, Object(BindingGVK, "", "")} {
		builder = builder.Watches(object, enqueue)
	}
	for _, gvk := range resourceGVKs {
		builder = builder.Watches(Object(gvk, "", ""), enqueue)
	}
	return builder.Complete(r)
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
	mas := Object(MASGVK, request.Namespace, request.Name)
	err := r.Get(ctx, request.NamespacedName, mas)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	absent := apierrors.IsNotFound(err)
	existing := &unstructured.UnstructuredList{}
	existing.SetGroupVersionKind(BindingGVK.GroupVersion().WithKind("MediationBindingList"))
	if err := r.List(ctx, existing, client.InNamespace(request.Namespace)); err != nil {
		return ctrl.Result{}, err
	}
	workloads := map[string]bool{}
	if !absent {
		apps, found, err := unstructured.NestedSlice(mas.Object, "spec", "apps")
		if err != nil || !found {
			return ctrl.Result{}, fmt.Errorf("MAS spec.apps must be an array")
		}
		for _, value := range apps {
			app, ok := value.(map[string]interface{})
			if !ok {
				return ctrl.Result{}, fmt.Errorf("invalid MAS app")
			}
			name, ok := app["kubernetesWorkloadName"].(string)
			if !ok || !safeName(name) || workloads[name] {
				return ctrl.Result{}, fmt.Errorf("workload names must be explicit and unique")
			}
			workloads[name] = true
		}
	}
	for _, binding := range existing.Items {
		name, _, _ := unstructured.NestedString(binding.Object, "spec", "masName")
		if name != request.Name {
			continue
		}
		if binding.GetAnnotations()[DeAdoptAnnotation] != "" || binding.GetDeletionTimestamp() != nil {
			if err := r.deAdopt(ctx, &binding); err != nil {
				return ctrl.Result{}, err
			}
			workload, _, _ := unstructured.NestedString(binding.Object, "spec", "workloadName")
			delete(workloads, workload)
			continue
		}
		workload, _, _ := unstructured.NestedString(binding.Object, "spec", "workloadName")
		if absent || !workloads[workload] {
			if err := r.fail(ctx, &binding, "Orphaned"); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	for workload := range workloads {
		if err := r.adopt(ctx, mas, workload); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r *Reconciler) adopt(ctx context.Context, mas *unstructured.Unstructured, workload string) error {
	name := BindingName(mas.GetName(), workload)
	b := Object(BindingGVK, mas.GetNamespace(), name)
	err := r.Get(ctx, client.ObjectKeyFromObject(b), b)
	if apierrors.IsNotFound(err) {
		b.Object["spec"] = map[string]interface{}{"masName": mas.GetName(), "masUID": string(mas.GetUID()), "workloadName": workload, "deploymentUID": "", "profileName": "", "configurationHash": ""}
		b.SetFinalizers([]string{finalizer})
		if err := r.Create(ctx, b); err != nil {
			return err
		}
	} else if err != nil {
		return err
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
	if uid, _, _ := unstructured.NestedString(b.Object, "spec", "deploymentUID"); uid != "" && uid != string(dep.UID) {
		return r.fail(ctx, b, "DeploymentUIDChanged")
	}
	if err := r.validateSelector(ctx, dep); err != nil {
		return r.fail(ctx, b, "AmbiguousSelector")
	}
	profileName := mas.GetAnnotations()[ProfileAnnotation]
	if !safeName(profileName) {
		return r.fail(ctx, b, "ProfileMissing")
	}
	profile := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: profileName}, profile); err != nil {
		if apierrors.IsNotFound(err) {
			return r.fail(ctx, b, "ProfileMissing")
		}
		return err
	}
	raw := profile.Data[workload+".sidecar-spec.yaml"]
	parsedProfile, err := parseProfile(raw, mas.GetName(), r.Config.AllowInsecureDevelopment)
	if err != nil {
		return r.fail(ctx, b, "InvalidProfile", err)
	}
	localIdentity, localErr := parsedLocalRouteIdentity(parsedProfile)
	if localErr != nil {
		return r.fail(ctx, b, "InvalidLocalIdentity")
	}
	var localBinding *envoy.LocalWorkloadBinding
	if localIdentity != nil {
		localBinding = &envoy.LocalWorkloadBinding{BindingUID: string(b.GetUID()), Identity: *localIdentity, Pods: map[string][]string{}}
		if rawBinding := profile.Data[workload+".local-workload.json"]; rawBinding != "" {
			localBinding = &envoy.LocalWorkloadBinding{}
			if err := json.Unmarshal([]byte(rawBinding), localBinding); err != nil {
				return r.fail(ctx, b, "InvalidLocalBinding")
			}
		}
	}
	if err := r.revokeLocalApprovals(ctx, dep.Namespace, name, localBinding); err != nil {
		return r.fail(ctx, b, "LocalRevocationFailed")
	}
	if localBinding != nil {
		if localBinding.Identity != *localIdentity || localBinding.BindingUID != string(b.GetUID()) {
			return r.fail(ctx, b, "LocalBindingIdentityMismatch")
		}
		if err := r.validateLocalApprovals(ctx, dep, *localBinding); err != nil {
			return r.fail(ctx, b, localApprovalReason(err))
		}
	}

	values := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, values); err != nil {
		return r.fail(ctx, b, "RuntimeMissing")
	}
	if err := validateParsedProfileRuntime(parsedProfile, values.Data, r.Config.AllowInsecureDevelopment); err != nil {
		return r.fail(ctx, b, "InvalidRuntime")
	}
	secretName := profile.Data[workload+".journal-secret"]
	secretVersion := ""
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
		for key, path := range map[string]string{"AUDIT_JOURNAL_TLS_CA_FILE": "/etc/sidecar/journal/ca.crt", "AUDIT_JOURNAL_TLS_CERT_FILE": "/etc/sidecar/journal/tls.crt", "AUDIT_JOURNAL_TLS_KEY_FILE": "/etc/sidecar/journal/tls.key"} {
			if values.Data[key] != path {
				return r.fail(ctx, b, "InvalidJournalMount")
			}
		}
	} else {
		secretName = ""
	}
	cfgHash := configurationHash(raw, values.Data, r.Config.Release, secretVersion)
	if localBinding != nil && len(localBinding.Pods) > 0 && localBinding.ConfigurationHash != cfgHash {
		return r.fail(ctx, b, "LocalApprovalHashMismatch")
	}

	base := dep.DeepCopy()
	if err := patchTemplate(dep, name, cfgHash, name+"-profile", secretName, r.Config.Release, values.Data); err != nil {
		return r.fail(ctx, b, "OwnershipConflict")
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

	if err := r.upsert(ctx, cm, name); err != nil {
		return r.fail(ctx, b, "ResourceConflict")
	}
	for _, object := range desiredResources(dep.Namespace, name, values.Data, r.Config, requiresInboundTLS(parsedProfile)) {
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
	statuses["Qualified"] = ready && journal && probeErr == nil
	if statuses["Qualified"] {
		reason = "VerifiedProxyAndJournal"
	}
	return r.status(ctx, b, statuses, reason)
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
		if err != nil || !proxy || !journal {
			return proxy, journal, err
		}
	}
	return true, true, nil
}

func (r *Reconciler) deAdopt(ctx context.Context, b *unstructured.Unstructured) error {
	cfgHash, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
	if cfgHash == "" && b.GetDeletionTimestamp() != nil {
		empty, err := r.neverAdopted(ctx, b)
		if err != nil {
			return err
		}
		if empty {
			return r.finishDeAdoption(ctx, b, "NeverAdopted")
		}
	}
	if cfgHash == "" || b.GetAnnotations()[DeAdoptAnnotation] != cfgHash {
		return r.fail(ctx, b, "DeAdoptHashMismatch")
	}
	workload, _, _ := unstructured.NestedString(b.Object, "spec", "workloadName")
	dep := &appsv1.Deployment{}
	err := r.Get(ctx, types.NamespacedName{Namespace: b.GetNamespace(), Name: workload}, dep)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil {
		uid, _, _ := unstructured.NestedString(b.Object, "spec", "deploymentUID")
		if uid != string(dep.UID) {
			return r.fail(ctx, b, "DeploymentUIDChanged")
		}
		if dep.Spec.Template.Labels[ownerLabel] == b.GetName() {
			base := dep.DeepCopy()
			if err := removeTemplate(dep, b.GetName()); err != nil {
				return r.fail(ctx, b, "OwnershipConflict")
			}
			if err := r.Patch(ctx, dep, client.MergeFrom(base)); err != nil {
				return err
			}
		}
	}
	for _, gvk := range append(resourceGVKs, corev1.SchemeGroupVersion.WithKind("ConfigMap")) {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := r.List(ctx, list, client.InNamespace(b.GetNamespace()), client.MatchingLabels{ownerLabel: b.GetName()}); err != nil {
			return err
		}
		for _, o := range list.Items {
			if err := r.Delete(ctx, &o); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	if err == nil {
		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		converged := desired > 0 && dep.Status.Replicas == desired && dep.Status.ReadyReplicas == desired && dep.Status.UpdatedReplicas == desired &&
			(dep.Status.TerminatingReplicas == nil || *dep.Status.TerminatingReplicas == 0)
		if dep.Spec.Replicas != nil && *dep.Spec.Replicas == 0 {
			// Maintenance can deliberately stop a workload before de-adoption.
			// No updated/ready replica can appear until it is started again; wait
			// instead for the deployment controller to observe full scale-down.
			converged = dep.Status.Replicas == 0 && dep.Status.UpdatedReplicas == 0 && dep.Status.ReadyReplicas == 0 &&
				dep.Status.AvailableReplicas == 0 && dep.Status.UnavailableReplicas == 0 &&
				(dep.Status.TerminatingReplicas == nil || *dep.Status.TerminatingReplicas == 0)
		}
		if dep.Status.ObservedGeneration < dep.Generation || !converged {
			return r.status(ctx, b, map[string]bool{"Qualified": false, "DeAdopted": false}, "AwaitingDeAdoptionRollout")
		}
	}
	return r.finishDeAdoption(ctx, b, "DeAdopted")
}

// An empty hash alone is not proof: older partial adoptions may have created
// resources or patched a workload before the binding metadata was committed.
func (r *Reconciler) neverAdopted(ctx context.Context, b *unstructured.Unstructured) (bool, error) {
	for _, field := range []string{"deploymentUID", "profileName"} {
		value, _, err := unstructured.NestedString(b.Object, "spec", field)
		if err != nil || value != "" {
			return false, err
		}
	}
	deployments := &appsv1.DeploymentList{}
	if err := r.List(ctx, deployments, client.InNamespace(b.GetNamespace())); err != nil {
		return false, err
	}
	workload, _, _ := unstructured.NestedString(b.Object, "spec", "workloadName")
	for _, dep := range deployments.Items {
		if dep.Spec.Template.Labels[ownerLabel] == b.GetName() {
			return false, nil
		}
		if raw := dep.Spec.Template.Annotations[ownershipAnnotation]; raw != "" {
			var ledger ownership
			if err := json.Unmarshal([]byte(raw), &ledger); err != nil {
				if dep.Name == workload {
					return false, nil
				}
			} else if ledger.Applied["label:"+ownerLabel] == b.GetName() {
				return false, nil
			}
		}
	}
	for _, gvk := range append(resourceGVKs, corev1.SchemeGroupVersion.WithKind("ConfigMap")) {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := r.List(ctx, list, client.InNamespace(b.GetNamespace()), client.MatchingLabels{ownerLabel: b.GetName()}); err != nil {
			return false, err
		}
		if len(list.Items) != 0 {
			return false, nil
		}
	}
	return true, nil
}

func (r *Reconciler) finishDeAdoption(ctx context.Context, b *unstructured.Unstructured, reason string) error {
	if err := r.status(ctx, b, map[string]bool{"Qualified": false, "DeAdopted": true}, reason); err != nil {
		return err
	}
	base := b.DeepCopy()
	retained := []string{}
	for _, f := range b.GetFinalizers() {
		if f != finalizer {
			retained = append(retained, f)
		}
	}
	b.SetFinalizers(retained)
	if strings.Join(base.GetFinalizers(), ",") == strings.Join(retained, ",") {
		return nil
	}
	return r.Patch(ctx, b, client.MergeFrom(base))
}
