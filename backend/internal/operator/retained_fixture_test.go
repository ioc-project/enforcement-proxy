package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"reflect"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"strings"
	"time"
)

func (r *Reconciler) reconcileLegacyFixture(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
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
		if err := r.adoptLegacyFixture(ctx, mas, workload); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r *Reconciler) adoptLegacyFixture(ctx context.Context, mas *unstructured.Unstructured, workload string) error {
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
	if r.canonical != nil {
		base := b.DeepCopy()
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
	if r.canonical == nil && b.GetAnnotations()[canonicalSourceAnnotation] != "" {
		return r.fail(ctx, b, "CanonicalIdentityRequired")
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
	if r.canonical != nil {
		profile.Data = map[string]string{workload + ".sidecar-spec.yaml": r.canonical.profiles[workload], workload + ".journal-secret": r.canonical.source.Data["journal-secret"], workload + ".journal-writer-uri-san": r.canonical.source.Data["journal-writer-uri-san"]}
	} else if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: profileName}, profile); err != nil {
		if apierrors.IsNotFound(err) {
			return r.fail(ctx, b, "ProfileMissing")
		}
		return err
	}
	raw := profile.Data[workload+".sidecar-spec.yaml"]
	masID := mas.GetName()
	if r.canonical != nil {
		masID = r.canonical.ids.MASID
	}
	parsedProfile, err := parseProfile(raw, masID, r.Config.AllowInsecureDevelopment)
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
	if r.canonical == nil {
		if err := r.revokeLocalApprovals(ctx, dep.Namespace, name, localBinding); err != nil {
			return r.fail(ctx, b, "LocalRevocationFailed")
		}
	}
	if localBinding != nil {
		if localBinding.Identity != *localIdentity || localBinding.BindingUID != string(b.GetUID()) {
			return r.fail(ctx, b, "LocalBindingIdentityMismatch")
		}
		if r.canonical == nil {
			if err := r.validateLocalApprovals(ctx, dep, *localBinding); err != nil {
				return r.fail(ctx, b, localApprovalReason(err))
			}
		}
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
	hashProfile := raw
	if r.canonical != nil {
		hashProfile = string(r.canonical.source.UID) + "\x00" + r.canonical.revision + "\x00" + raw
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
	statuses["Qualified"] = ready && journal && probeErr == nil
	if r.canonical != nil && len(r.canonical.unsupported[workload]) > 0 {
		statuses["Qualified"] = false
		reason = "PartialUnsupportedCoverage"
	}
	if statuses["Qualified"] {
		reason = "VerifiedProxyAndJournal"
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
		phase := "Prepared"
		if statuses["Qualified"] {
			phase = "Active"
		}
		return r.writeCanonicalGrant(ctx, b, pods, len(pods) == 0, phase)
	}
	return nil
}

const ProfileAnnotation = "ioc.cisco.com/mediation-profile"
const DeAdoptAnnotation = "ioc.cisco.com/de-adopt"

var MASGVK = schema.GroupVersionKind{Group: "casa.io", Version: "v1alpha1", Kind: "MultiAgentSystem"}

func (r *Reconciler) validateLocalApprovals(ctx context.Context, dep *appsv1.Deployment, binding envoy.LocalWorkloadBinding) error {
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" {
		sa = "default"
	}
	if !binding.Identity.Valid() || binding.Identity.Namespace != dep.Namespace || binding.Identity.DeploymentUID != string(dep.UID) || binding.Identity.ServiceAccount != sa {
		return fmt.Errorf("local binding does not match Deployment")
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(dep.Namespace)); err != nil {
		return err
	}
	byUID := map[string]corev1.Pod{}
	for _, pod := range pods.Items {
		byUID[string(pod.UID)] = pod
	}
	for uid, ips := range binding.Pods {
		pod, ok := byUID[uid]
		if !ok {
			return fmt.Errorf("approved Pod does not exist")
		}
		if pod.Annotations[hashAnnotation] != binding.ConfigurationHash || pod.DeletionTimestamp != nil || pod.Spec.ServiceAccountName != sa || pod.Labels[ownerLabel] != dep.Spec.Template.Labels[ownerLabel] {
			return fmt.Errorf("approved Pod is not current workload")
		}
		if err := r.validateLocalPodOwner(ctx, pod, dep); err != nil {
			return err
		}
		if err := validateLocalPodProtection(pod); err != nil {
			return err
		}
		if err := validateAdmittedLocalArtifacts(pod, dep, r.Config.Release); err != nil {
			return err
		}
		if r.Probe == nil {
			return fmt.Errorf("local activation requires native proxy probe")
		}
		proxy, _, err := r.Probe.Check(ctx, pod, r.Config.Release)
		if err != nil || !proxy {
			return fmt.Errorf("local activation requires active qualified filter composition")
		}
		if err := validateApprovedIPs(ips, pod.Status.PodIPs); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reconciler) revokeLocalApprovals(ctx context.Context, namespace, name string, desired *envoy.LocalWorkloadBinding) error {
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name + "-profile"}, cm); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if cm.Labels[ownerLabel] != name {
		return fmt.Errorf("profile ownership conflict")
	}
	raw := cm.Data["local-workload.json"]
	if raw == "" {
		return nil
	}
	var old envoy.LocalWorkloadBinding
	if err := json.Unmarshal([]byte(raw), &old); err != nil {
		return err
	}
	retained := map[string][]string{}
	if desired != nil && desired.BindingUID == old.BindingUID && desired.Identity == old.Identity && desired.ConfigurationHash == old.ConfigurationHash {
		for uid, ips := range old.Pods {
			for _, ip := range ips {
				if contains(desired.Pods[uid], ip) {
					retained[uid] = append(retained[uid], ip)
				}
			}
		}
	}
	if reflect.DeepEqual(old.Pods, retained) {
		return nil
	}
	before := cm.DeepCopy()
	old.Pods = retained
	rendered, err := json.Marshal(old)
	if err != nil {
		return err
	}
	cm.Data["local-workload.json"] = string(rendered)
	// A stale cache read must not restore a permission removed by another update.
	return r.Patch(ctx, cm, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}

func localApprovalReason(err error) string {
	switch err.Error() {
	case "admitted identity projection differs from protected template", "admitted protected volume differs from protected template":
		return "LocalProjectionMismatch"
	case "unsafe admitted proxy mount", "missing admitted proxy mount", "admitted proxy mount shadows protected path":
		return "LocalProxyMountMismatch"
	case "local activation requires native proxy probe", "local activation requires active qualified filter composition":
		return "LocalProxyUnqualified"
	case "trusted installer does not match protected template", "trusted installer volume differs from protected template", "unexpected trusted installer", "missing trusted installer", "unexpected trusted init artifact":
		return "LocalInstallerMismatch"
	case "approved Pod does not exist", "approved Pod is not current workload":
		return "LocalPodNotCurrent"
	case "approved Pod IPs mismatch", "invalid approved Pod IP":
		return "LocalPodIPMismatch"
	case "local workload mode requires administrator-qualified Istio CNI, not Pod iptables init":
		return "LocalCNIRequired"
	default:
		return "InvalidLocalIdentity"
	}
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
