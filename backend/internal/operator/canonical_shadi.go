// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"strconv"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/shadiverifier"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const shadiContainersAnnotation = "ioc.cisco.com/shadi-containers"
const shadiCredentialEpoch = "ioc.cisco.com/shadi-credential-epoch"
const shadiBindingSourceUID = "ioc.cisco.com/shadi-binding-source-uid"

// Canonical SHADi uses the same declaration/lease contract as transparent Envoy.
// Hosts are generated trusted sidecars; only their own credential projection and
// the application's private emptyDir IPC cross the container boundary.
func (r *Reconciler) reconcileCanonicalSHADi(ctx context.Context, source *corev1.ConfigMap, ids reconciler.IdentityConfig) (ctrl.Result, error) {
	pending := func(reason string) (ctrl.Result, error) {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, r.suspendCanonical(ctx, source.Name, reason)
	}
	if source.Data["adapter"] != "shadi" {
		return pending("InvalidAdapterSelection")
	}
	if len(ids.Workloads) == 0 {
		return ctrl.Result{}, r.retireCanonical(ctx, source.Name, nil)
	}
	runtime := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		return ctrl.Result{}, err
	}
	for _, key := range []string{"CF_ENFORCEMENT_ALLOW_PLAINTEXT", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL"} {
		if runtime.Data[key] == "true" && !r.Config.AllowInsecureDevelopment {
			return pending("InsecureSHADiRuntimeRequiresDevelopmentPolicy")
		}
	}
	for _, key := range []string{"SHADI_HOST_IMAGE", "SHADI_MCP_HOST_IMAGE", "SHADI_VERIFIER_IMAGE"} {
		if !digestImage.MatchString(runtime.Data[key]) {
			return pending("SHADiRequiresQualifiedImmutableImages")
		}
	}
	namespace := source.Data["namespace"]
	binding, err := r.canonicalSHADiBinding(ctx, source)
	if err != nil {
		return pending("SHADiBindingOwnershipConflict")
	}
	name := binding.GetName()
	if binding.GetUID() == "" { // A real API assigns the UID before activation material can be built.
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	if retired, err := r.retirePublishedSHADiHosts(ctx, binding); err != nil {
		return ctrl.Result{}, err
	} else if retired {
		return ctrl.Result{RequeueAfter: time.Millisecond}, nil
	}
	model, deps, members, err := r.canonicalSHADiModel(ctx, namespace, ids, name)
	if err != nil {
		return pending("IncompleteSHADiApplicationIntegration")
	}
	epoch := r.Config.Installation + ":" + string(binding.GetUID())
	credentialEpoch := binding.GetAnnotations()[shadiCredentialEpoch]
	if credentialEpoch == "" {
		credentialEpoch = "1"
	}
	opts := reconciler.SHADiOptions{Installation: r.Config.Installation, Epoch: epoch + ":" + credentialEpoch, OutputDirectory: "/var/run/ioc-generated", VerifierService: name + "-verifier", VerifierHost: name + "-verifier", ListenerPort: 8443, WorkloadServices: map[string]string{}, QualifiedIPC: true, IdentityBinary: runtime.Data["SHADI_IDENTITY_BINARY"]}
	for dep, member := range members {
		opts.WorkloadServices[member.Reference] = dep
	}
	plan, err := reconciler.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		return pending("UnsupportedSHADiApplicationTopology")
	}
	// The planner qualifies the declared owner endpoint first; a same-Pod executor
	// then uses loopback, with inbound application ports excluded by NetworkPolicy.
	for key, host := range plan.SHADi.Hosts {
		if host.Executor != "" {
			u, e := url.Parse(host.Executor)
			if e != nil {
				return pending("InvalidSHADiExecutor")
			}
			u.Host = "127.0.0.1:" + u.Port()
			host.Executor = u.String()
			plan.SHADi.Hosts[key] = host
		}
	}
	revision, _ := ids.Revision()
	desiredSource := map[string]string{}
	for key, value := range source.Data {
		if key != "identity.yaml" {
			desiredSource[key] = value
		}
	}
	// ResourceVersion still fences the final authoritative source reread, but
	// controller status and other metadata do not change the desired setup.
	raw, _ := json.Marshal(struct {
		Plan                               *reconciler.SHADiPlan
		IdentityRevision, Epoch, SourceUID string
		SourceData, Runtime                map[string]string
	}{plan.SHADi, revision, opts.Epoch, string(source.UID), desiredSource, runtime.Data})
	plan.Generation = hash(raw)
	oldGeneration, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	if oldGeneration != plan.Generation {
		if err := r.writeCanonicalGrant(ctx, binding, nil, true, "Updating"); err != nil {
			return ctrl.Result{}, err
		}
		before := binding.DeepCopy()
		_ = unstructured.SetNestedField(binding.Object, plan.Generation, "spec", "configurationHash")
		_ = unstructured.SetNestedField(binding.Object, revision, "spec", "identityRevision")
		_ = unstructured.SetNestedField(binding.Object, ids.MASID, "spec", "masID")
		if err := r.Patch(ctx, binding, client.MergeFrom(before)); err != nil {
			return ctrl.Result{}, err
		}
	}
	activation := &runtimegate.Reference{Kubernetes: &runtimegate.KubernetesConfig{Namespace: namespace, Binding: name, BindingUID: string(binding.GetUID()), Epoch: epoch, Generation: plan.Generation, PodUIDPath: "/etc/sidecar/pod/uid", TokenPath: "/etc/sidecar/api/token", CAPath: "/etc/sidecar/api/ca.crt"}}
	files, expiry, err := r.canonicalSHADiArtifacts(ctx, binding, plan, opts, activation)
	if err != nil {
		return pending("SHADiCredentialGenerationUnavailable")
	}
	if !time.Now().Before(expiry) {
		return pending("SHADiCredentialsExpired")
	}
	// Rotate at two thirds of the issued lifetime using the persisted epoch. Old
	// admissions are revoked before a new physical generation is staged.
	material := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: shadiMaterialName(name, plan.Generation)}, material); err != nil {
		return ctrl.Result{}, err
	}
	issued, _ := time.Parse(time.RFC3339Nano, material.Annotations["issued-at"])
	if !issued.IsZero() && !time.Now().Before(issued.Add(expiry.Sub(issued)*2/3)) {
		if err := r.writeCanonicalGrant(ctx, binding, nil, true, "Updating"); err != nil {
			return ctrl.Result{}, err
		}
		before := binding.DeepCopy()
		n, _ := strconv.ParseUint(credentialEpoch, 10, 64)
		annotations := binding.GetAnnotations()
		annotations[shadiCredentialEpoch] = strconv.FormatUint(n+1, 10)
		binding.SetAnnotations(annotations)
		return ctrl.Result{RequeueAfter: time.Millisecond}, r.Patch(ctx, binding, client.MergeFrom(before))
	}
	if err := r.ensureSHADiNetworkPolicy(ctx, namespace, name); err != nil {
		return ctrl.Result{}, err
	}
	changed := false
	for depName, dep := range deps {
		if err := r.ensureSHADiWorkloadPolicy(ctx, dep, name); err != nil {
			return ctrl.Result{}, err
		}
		desired, err := canonicalSHADiTemplate(dep, members[depName], ids.MASID, name, plan, runtime.Data)
		if err != nil {
			return pending("SHADiWorkloadProtectionConflict")
		}
		if desired.Spec.Template.Spec.ServiceAccountName != dep.Spec.Template.Spec.ServiceAccountName && (dep.Spec.Template.Spec.ServiceAccountName == "" || dep.Spec.Template.Spec.ServiceAccountName == "default") {
			sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: desired.Spec.Template.Spec.ServiceAccountName, Namespace: namespace, Labels: map[string]string{ownerLabel: name}}, AutomountServiceAccountToken: boolPointer(false)}
			if err := r.upsertSHADiObject(ctx, sa, name); err != nil {
				return ctrl.Result{}, err
			}
		}
		if err := r.ensureSHADiRuntimeAccess(ctx, desired, name); err != nil {
			return pending("SHADiRuntimeAccessConflict")
		}
		deps[depName] = desired
		if !reflect.DeepEqual(dep.Spec.Template, desired.Spec.Template) {
			changed = true
			if err := r.Patch(ctx, desired, client.MergeFrom(dep)); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	for host, h := range plan.SHADi.Hosts {
		if h.Role == "client" {
			continue
		}
		service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: host, Namespace: namespace, Labels: map[string]string{ownerLabel: name}}, Spec: corev1.ServiceSpec{Selector: deps[h.Workload].Spec.Selector.MatchLabels, Ports: []corev1.ServicePort{{Name: "slim", Port: int32(h.ListenPort), TargetPort: intstr.FromInt(h.ListenPort)}}}}
		if err := r.upsertSHADiObject(ctx, service, name); err != nil {
			return ctrl.Result{}, err
		}
	}
	physical, complete, err := r.canonicalSHADiPhysical(ctx, name, plan, opts, deps, files)
	if err != nil {
		return pending("SHADiPhysicalCredentialInstallationFailed")
	}
	if !complete {
		return ctrl.Result{RequeueAfter: time.Second}, r.writeCanonicalSHADiGrant(ctx, source, binding, nil, true, "Prepared")
	}
	var registry shadiverifier.Config
	if json.Unmarshal(files["verifier/config.json"], &registry) != nil {
		return pending("InvalidGeneratedSHADiRegistry")
	}
	registry.Hosts = physical
	if registry.Validate() != nil {
		return pending("InvalidPhysicalSHADiRegistry")
	}
	configRaw, _ := json.Marshal(registry)
	physicalHash := hash(configRaw)
	effective := map[string][]byte{}
	for key, value := range files {
		effective[key] = value
	}
	effective["verifier/config.json"] = configRaw
	profileKey := "verifier-" + physicalHash[:10]
	if err := r.publishSHADiDirectory(ctx, namespace, name, plan.Generation, profileKey, "verifier/", effective); err != nil {
		return ctrl.Result{}, err
	}
	existingVerifier := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name + "-verifier"}, existingVerifier); err == nil && existingVerifier.Spec.Template.Annotations["ioc.cisco.com/shadi-physical-registry"] != physicalHash {
		if err := r.writeCanonicalGrant(ctx, binding, nil, true, "Updating"); err != nil {
			return ctrl.Result{}, err
		}
	} else if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	verifier := canonicalSHADiVerifier(namespace, name, plan, runtime.Data)
	verifier.Spec.Template.Annotations["ioc.cisco.com/shadi-physical-registry"] = physicalHash
	credentialName := shadiDirectoryName(name, plan.Generation, profileKey)
	verifier.Spec.Template.Spec.Volumes[0].Projected.Sources[0].Secret.Name = credentialName
	verifier.Spec.Template.Spec.Volumes[0].Projected.Sources[1].ConfigMap.Name = credentialName
	if runtime.Data["AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL"] != "true" {
		journalName, writer := source.Data["journal-secret"], source.Data["journal-writer-uri-san"]
		journal := &corev1.Secret{}
		if journalName == "" || writer == "" {
			return pending("SHADiJournalCredentialsRequired")
		}
		if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: journalName}, journal); err != nil {
			return ctrl.Result{}, err
		}
		if err := validateJournalSecret(journal, writer, runtime.Data["AUDIT_JOURNAL_WRITER_IDENTITIES"]); err != nil {
			return pending("InvalidSHADiJournalCredentials")
		}
		mode := int32(0440)
		verifier.Spec.Template.Spec.Volumes = append(verifier.Spec.Template.Spec.Volumes, corev1.Volume{Name: "journal", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: journalName, DefaultMode: &mode}}})
		verifier.Spec.Template.Spec.Containers[0].VolumeMounts = append(verifier.Spec.Template.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: "journal", MountPath: "/run/journal", ReadOnly: true})
		setSHADiEnv(&verifier.Spec.Template.Spec.Containers[0], map[string]string{"AUDIT_JOURNAL_TLS_CA_FILE": "/run/journal/ca.crt", "AUDIT_JOURNAL_TLS_CERT_FILE": "/run/journal/tls.crt", "AUDIT_JOURNAL_TLS_KEY_FILE": "/run/journal/tls.key"})
	}
	if err := r.upsertSHADiObject(ctx, verifier, name); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.upsertSHADiObject(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name + "-verifier", Namespace: namespace, Labels: map[string]string{ownerLabel: name}}, AutomountServiceAccountToken: boolPointer(false)}, name); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.ensureSHADiRuntimeAccess(ctx, verifier, name); err != nil {
		return pending("SHADiRuntimeAccessConflict")
	}
	for host, h := range plan.SHADi.Hosts {
		if h.Role == "client" {
			continue
		}
		service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: host, Namespace: namespace, Labels: map[string]string{ownerLabel: name}}, Spec: corev1.ServiceSpec{Selector: deps[h.Workload].Spec.Selector.MatchLabels, Ports: []corev1.ServicePort{{Name: "slim", Port: int32(h.ListenPort), TargetPort: intstr.FromInt(h.ListenPort)}}}}
		if err := r.upsertSHADiObject(ctx, service, name); err != nil {
			return ctrl.Result{}, err
		}
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name + "-verifier", Namespace: namespace, Labels: map[string]string{ownerLabel: name}}, Spec: corev1.ServiceSpec{Selector: map[string]string{ownerLabel: name, "ioc.cisco.com/shadi-role": "verifier"}, Ports: []corev1.ServicePort{{Name: "authorize", Port: 8443, TargetPort: intstr.FromInt(8443)}}}}
	if err := r.upsertSHADiObject(ctx, service, name); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.ensureSHADiNetworkPolicy(ctx, namespace, name); err != nil {
		return ctrl.Result{}, err
	}
	for depName, dep := range deps {
		if raw := model.Services[depName].Environment["SHADI_PUBLIC_INGRESS_PORT"]; raw != "" {
			port, err := strconv.Atoi(raw)
			if err != nil || port < 1 || port > 65535 {
				return pending("InvalidSHADiPublicIngressPolicy")
			}
			tcp := corev1.ProtocolTCP
			public := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: name + "-public-" + hash([]byte(depName))[:8], Namespace: namespace, Labels: map[string]string{ownerLabel: name}}, Spec: networkingv1.NetworkPolicySpec{PodSelector: *dep.Spec.Selector.DeepCopy(), PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: intstrPointer(port)}}}}}}
			if err := r.upsertSHADiObject(ctx, public, name); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	coverage := map[string]interface{}{"mediated": int64(len(plan.SHADi.Routes)), "unsupported": []interface{}{}}
	for _, entry := range model.Services {
		if entry.Environment["OPENAI_BASE_URL"] != "" || entry.Environment["AI_GATEWAY_BASE_URL"] != "" {
			coverage["unsupported"] = []interface{}{"LLM/provider connections remain direct"}
		}
	}
	beforeCoverage := binding.DeepCopy()
	_ = unstructured.SetNestedMap(binding.Object, coverage, "status", "coverage")
	if err := r.Status().Patch(ctx, binding, client.MergeFrom(beforeCoverage)); err != nil {
		return ctrl.Result{}, err
	}
	if changed {
		return ctrl.Result{RequeueAfter: time.Second}, r.writeCanonicalSHADiGrant(ctx, source, binding, nil, true, "Prepared")
	}
	grant, complete, err := r.qualifyCanonicalSHADi(ctx, name, plan, deps, verifier)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !complete {
		return ctrl.Result{RequeueAfter: time.Second}, r.writeCanonicalSHADiGrant(ctx, source, binding, nil, true, "Prepared")
	}
	if expiry.Before(time.Now().Add(runtimegate.DefaultMaxLease)) {
		return pending("SHADiCredentialRotationPending")
	}
	return ctrl.Result{RequeueAfter: 5 * time.Second}, r.writeCanonicalSHADiGrant(ctx, source, binding, grant, false, "Active", expiry)
}

func (r *Reconciler) writeCanonicalSHADiGrant(ctx context.Context, source *corev1.ConfigMap, binding *unstructured.Unstructured, pods map[string][]string, revoked bool, phase string, expiry ...time.Time) error {
	if err := r.writeCanonicalGrant(ctx, binding, pods, revoked, phase, expiry...); err != nil {
		return err
	}
	qualified := phase == "Active" && !revoked && len(pods) > 0
	reason := "AwaitingSHADiPhysicalQualification"
	if qualified {
		reason = "VerifiedSHADiGeneration"
	}
	// These calls follow staging of the generated configuration. Physical
	// qualification is reported only after the fresh grant was published;
	// SHADi journal reachability has no probe here and is not asserted.
	if err := r.status(ctx, binding, map[string]bool{"ProfileResolved": true, "DeploymentPatched": true, "ProxyReady": qualified, "Qualified": qualified}, reason); err != nil {
		return err
	}
	return r.reportIdentity(ctx, source, phase, reason)
}
