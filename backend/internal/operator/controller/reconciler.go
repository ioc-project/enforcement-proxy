// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"encoding/json"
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
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlbuilder "sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	watchscope "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/watches"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type Reconciler struct {
	client.Client
	canonical     *canonicalContext
	Config        Config
	Probe         Probe
	Recorder      record.EventRecorder
	releaseError  error
	indexedReader client.Reader
	// APIReader performs authoritative reads; nil falls back to Client.
	APIReader client.Reader
}

func (r *Reconciler) SetupWithManager(manager ctrl.Manager) error {
	if r.Config.Installation == "" || r.Config.Namespace == "" || len(r.Config.WorkloadNamespaces) == 0 {
		return diagnosticError("installation, operator namespace and workload namespace scopes are required")
	}
	{
		r.indexedReader = manager.GetCache()
		r.APIReader = manager.GetAPIReader()
		enqueue := handler.EnqueueRequestsFromMapFunc(r.requestsForObject)
		builder := ctrl.NewControllerManagedBy(manager).For(&corev1.ConfigMap{}).Watches(&corev1.ConfigMap{}, enqueue)
		builder = builder.Watches(Object(BindingGVK, "", ""), enqueue, ctrlbuilder.WithPredicates(watchscope.BindingPredicate()))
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
		b.SetAnnotations(map[string]string{kube.InstallationAnnotation: kube.InstallationOwner(r.Config), canonicalSourceAnnotation: r.canonical.source.Name})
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
	if r.canonical != nil {
		previousOwner, _, _ := unstructured.NestedString(b.Object, "spec", "masUID")
		if previousOwner != "" && previousOwner != string(mas.GetUID()) {
			if err := r.activation().Write(ctx, b, nil, true, "Updating"); err != nil {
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
		return r.reporter().Fail(ctx, b, "MASUIDChanged")
	}
	if r.releaseError != nil {
		return r.reporter().Fail(ctx, b, "InvalidRelease", r.releaseError)
	}
	if err := r.Config.Validate(); err != nil {
		return r.reporter().Fail(ctx, b, "InvalidRelease", err)
	}
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: mas.GetNamespace(), Name: workload}, dep); err != nil {
		if apierrors.IsNotFound(err) {
			return r.reporter().Fail(ctx, b, "DeploymentMissing")
		}
		return err
	}
	if dep.UID == "" || dep.DeletionTimestamp != nil {
		return r.reporter().Fail(ctx, b, "DeploymentOwnerUnavailable")
	}
	if uid, _, _ := unstructured.NestedString(b.Object, "spec", "deploymentUID"); uid != "" && uid != string(dep.UID) {
		// The protected declaration selects this exact owner reference. Revoke
		// its previous physical grants before staging the new UID; template and
		// Pod provenance checks still have to qualify the replacement in full.
		if err := r.activation().Write(ctx, b, nil, true, "Updating"); err != nil {
			return err
		}
	}
	if err := r.qualification().ValidateSelector(ctx, dep); err != nil {
		return r.reporter().Fail(ctx, b, "AmbiguousSelector")
	}
	profileName := r.canonical.source.Name
	raw := r.canonical.profiles[workload]
	parsedProfile, err := parseCanonicalProfile(raw, r.canonical.ids.MASID, r.Config.AllowInsecureDevelopment)
	if err != nil {
		return r.reporter().Fail(ctx, b, "InvalidGeneratedProfile", err)
	}
	localIdentity, localErr := parsedLocalRouteIdentity(parsedProfile)
	if localErr != nil {
		return r.reporter().Fail(ctx, b, "InvalidLocalIdentity")
	}
	var localBinding *envoy.LocalWorkloadBinding
	if localIdentity != nil {
		localBinding = &envoy.LocalWorkloadBinding{BindingUID: string(b.GetUID()), Identity: *localIdentity, Pods: map[string][]string{}}
	}

	values := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, values); err != nil {
		return r.reporter().Fail(ctx, b, "RuntimeMissing")
	}
	if r.canonical != nil {
		if values.Data == nil {
			values.Data = map[string]string{}
		}
		values.Data["IOC_KUBERNETES_ACTIVATION"] = "true"
		if r.canonical.members[workload].Kind == reconciler.MCPResource {
			integration, err := r.envoyDiscovery().Loopback(ctx, dep)
			if err != nil {
				return r.reporter().Fail(ctx, b, "InvalidMCPLoopbackIntegration", err)
			}
			if integration != nil {
				values.Data["IOC_MCP_LOOPBACK_GUARD"] = integration.GuardImage
			}
		}
	}
	if err := validateParsedProfileRuntime(parsedProfile, values.Data, r.Config.AllowInsecureDevelopment); err != nil {
		return r.reporter().Fail(ctx, b, "InvalidRuntime")
	}
	providers, err := r.envoyDiscovery().ProviderTLS(ctx, dep)
	if err != nil {
		return r.reporter().Fail(ctx, b, "InvalidProviderTLS", err)
	}
	providerJSON, _ := json.Marshal(providers)
	hashProfile := raw
	if r.canonical != nil {
		hashProfile = string(r.canonical.source.UID) + "\x00" + r.canonical.revision + "\x00" + string(dep.UID) + "\x00" + raw
	}
	if len(providers) > 0 {
		hashProfile += "\x00" + string(providerJSON)
	}
	cfgHash := common.ConfigurationHash(hashProfile, values.Data, r.Config.Release)
	if localBinding != nil && len(localBinding.Pods) > 0 && localBinding.ConfigurationHash != cfgHash {
		return r.reporter().Fail(ctx, b, "LocalApprovalHashMismatch")
	}

	base := dep.DeepCopy()
	if r.canonical != nil {
		previous, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
		if previous != "" && previous != cfgHash {
			if err := r.activation().Write(ctx, b, nil, true, "Updating"); err != nil {
				return err
			}
		}
		if err := kube.EnsureRuntimeAccess(ctx, r, dep, name); err != nil {
			return r.reporter().Fail(ctx, b, "RuntimeAccessConflict", err)
		}
		if err := patchCanonicalEnvironment(dep, r.canonical.members[workload], r.canonical.ids.MASID); err != nil {
			return r.reporter().Fail(ctx, b, "IdentityOwnershipConflict", err)
		}
	}
	if err := patchTemplate(dep, name, cfgHash, name+"-profile", r.Config.Release, values.Data); err != nil {
		return r.reporter().Fail(ctx, b, "OwnershipConflict")
	}
	if r.canonical != nil {
		if err := patchCanonicalRuntimeTemplate(dep); err != nil {
			return r.reporter().Fail(ctx, b, "RuntimeProjectionConflict", err)
		}
		if localIdentity != nil {
			localBinding, err = r.autoLocalApprovals(ctx, dep, b, *localIdentity, cfgHash)
			if err != nil {
				return r.reporter().Fail(ctx, b, "IncompletePodObservation")
			}
		}
	}
	if err := r.qualification().CheckSelectors(ctx, dep, name); err != nil {
		return r.reporter().Fail(ctx, b, "IstioSelectorConflict")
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
	if len(providers) > 0 {
		cm.Data["provider-tls.json"] = string(providerJSON)
	}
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
	if err := (&install.Store{Client: r}).Upsert(ctx, cm, name); err != nil {
		return r.reporter().Fail(ctx, b, "ResourceConflict")
	}
	resourceConfig := r.Config
	resourceConfig.ProfileSHA256 = hash([]byte(raw))
	if r.canonical != nil {
		resourceConfig.RuntimeActivation = &runtimegate.KubernetesConfig{Namespace: dep.Namespace, Binding: name, BindingUID: string(b.GetUID()), Epoch: r.Config.Installation + ":" + string(b.GetUID()), Generation: cfgHash, PodUIDPath: "/etc/sidecar/pod/uid", TokenPath: "/etc/sidecar/api/token", CAPath: "/etc/sidecar/api/ca.crt"}
	}
	resources := desiredResources(dep.Namespace, name, values.Data, resourceConfig, requiresInboundTLS(parsedProfile))
	resources = append(resources, install.ProviderTLSResources(dep.Namespace, name, providers)...)
	resources = append(resources, install.InboundTLSPortResources(dep.Namespace, name, parsedProfile)...)
	for _, object := range resources {
		if err := (&install.Store{Client: r}).Upsert(ctx, object, name); err != nil {
			return r.reporter().Fail(ctx, b, "IstioResourceFailure")
		}
	}
	if !reflect.DeepEqual(base.Spec, dep.Spec) {
		if err := r.Patch(ctx, dep, client.MergeFrom(base)); err != nil {
			return err
		}
	}
	statuses := map[string]bool{"ProfileResolved": true, "DeploymentPatched": true, "ProxyReady": false, "AuditCFNReachable": false, "Qualified": false}
	reason := "AwaitingProxyQualification"
	ready, auditCFN, probeErr := r.qualification().Qualify(ctx, dep, name, cfgHash)
	statuses["ProxyReady"] = ready
	statuses["AuditCFNReachable"] = auditCFN
	participantsReady, participantErr := r.participants().Qualify(ctx, workload, parsedProfile)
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
	if err := r.reporter().Conditions(ctx, b, statuses, reason); err != nil {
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
		return r.activation().Write(ctx, b, pods, len(pods) == 0, phase)
	}
	return nil
}

// Watches are wake-up hints. Activation is renewed only from direct, bounded
// API reads, so a disconnected informer cannot renew cached topology forever.
func (r *Reconciler) Get(ctx context.Context, key client.ObjectKey, object client.Object, options ...client.GetOption) error {
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return reader.Get(ctx, key, object, options...)
}

func (r *Reconciler) List(ctx context.Context, list client.ObjectList, options ...client.ListOption) error {
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return reader.List(ctx, list, options...)
}

func (r *Reconciler) requestsForObject(ctx context.Context, object client.Object) []ctrl.Request {
	return (&watchscope.Mapper{Reader: r, Config: r.Config}).Requests(ctx, object)
}
