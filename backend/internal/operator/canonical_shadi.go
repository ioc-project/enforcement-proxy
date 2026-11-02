package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/shadiverifier"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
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

// A recreated protected declaration retains its exact prior installation-owned
// binding. Revoke before rotating the credential epoch and recording the new
// source UID; generated artifacts and physical Pod receipts must then requalify.
func (r *Reconciler) canonicalSHADiBinding(ctx context.Context, source *corev1.ConfigMap) (*unstructured.Unstructured, error) {
	namespace := source.Data["namespace"]
	if source.UID == "" || source.DeletionTimestamp != nil {
		return nil, fmt.Errorf("SHADi source is unavailable")
	}
	candidates, err := r.canonicalBindings(ctx, source.Name)
	if err != nil {
		return nil, err
	}
	var binding *unstructured.Unstructured
	for i := range candidates {
		candidate := &candidates[i]
		if candidate.GetNamespace() != namespace || candidate.GetAnnotations()[shadiCredentialEpoch] == "" {
			continue
		}
		if binding != nil {
			return nil, fmt.Errorf("ambiguous SHADi binding ownership")
		}
		binding = candidate
	}
	if binding == nil {
		name := "ioc-shadi-" + hash([]byte(r.Config.Installation + "|" + namespace + "|" + string(source.UID)))[:20]
		binding = Object(BindingGVK, namespace, name)
		if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); apierrors.IsNotFound(err) {
			binding.SetAnnotations(map[string]string{canonicalSourceAnnotation: source.Name, shadiCredentialEpoch: "1"})
			binding.SetLabels(map[string]string{ownerLabel: name})
			binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "pending"}
			return binding, r.Create(ctx, binding)
		} else if err != nil {
			return nil, err
		}
	}
	oldUID, _, _ := unstructured.NestedString(binding.Object, "spec", "masUID")
	originalUID := binding.GetAnnotations()[shadiBindingSourceUID]
	if originalUID == "" {
		originalUID = oldUID
	}
	expected := "ioc-shadi-" + hash([]byte(r.Config.Installation + "|" + namespace + "|" + originalUID))[:20]
	if oldUID == "" || binding.GetName() != expected || binding.GetDeletionTimestamp() != nil || binding.GetAnnotations()[canonicalSourceAnnotation] != source.Name || binding.GetLabels()[ownerLabel] != binding.GetName() {
		return nil, fmt.Errorf("SHADi binding ownership differs")
	}
	for field, want := range map[string]string{"masName": source.Name, "workloadName": source.Name, "profileName": source.Name, "deploymentUID": oldUID} {
		got, _, _ := unstructured.NestedString(binding.Object, "spec", field)
		if got != want {
			return nil, fmt.Errorf("SHADi binding provenance differs")
		}
	}
	credentialEpoch, err := strconv.ParseUint(binding.GetAnnotations()[shadiCredentialEpoch], 10, 64)
	if err != nil || credentialEpoch == 0 || credentialEpoch == ^uint64(0) {
		return nil, fmt.Errorf("invalid SHADi credential epoch")
	}
	if oldUID == string(source.UID) {
		return binding, nil
	}
	if binding.GetUID() == "" {
		return nil, fmt.Errorf("SHADi binding UID is missing")
	}
	if err := r.writeCanonicalGrant(ctx, binding, nil, true, "Updating"); err != nil {
		return nil, err
	}
	before := binding.DeepCopy()
	annotations := binding.GetAnnotations()
	annotations[shadiBindingSourceUID] = originalUID
	annotations[shadiCredentialEpoch] = strconv.FormatUint(credentialEpoch+1, 10)
	binding.SetAnnotations(annotations)
	_ = unstructured.SetNestedField(binding.Object, string(source.UID), "spec", "masUID")
	_ = unstructured.SetNestedField(binding.Object, string(source.UID), "spec", "deploymentUID")
	if err := r.Patch(ctx, binding, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
		return nil, err
	}
	return binding, nil
}

func boolPointer(v bool) *bool { return &v }
func shadiMaterialName(binding, generation string) string {
	return binding + "-material-" + generation[:12]
}
func shadiDirectoryName(binding, generation, host string) string {
	return binding + "-" + hash([]byte(host))[:8] + "-" + generation[:12]
}

func (r *Reconciler) canonicalSHADiArtifacts(ctx context.Context, b *unstructured.Unstructured, p reconciler.HTTPPlan, opts reconciler.SHADiOptions, activation *runtimegate.Reference) (map[string][]byte, time.Time, error) {
	signerName := "ioc-shadi-signer-" + hash([]byte(r.Config.Installation))[:20]
	signer := &corev1.Secret{}
	key := types.NamespacedName{Namespace: r.Config.Namespace, Name: signerName}
	if err := r.Get(ctx, key, signer); apierrors.IsNotFound(err) {
		ca, private, e := reconciler.NewSHADiSigner(r.Config.Installation)
		if e != nil {
			return nil, time.Time{}, e
		}
		signer = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{"ioc.cisco.com/installation": hash([]byte(r.Config.Installation))[:20]}}, Data: map[string][]byte{"ca.crt": ca, "ca.key": private}, Immutable: boolPointer(true)}
		if e = r.Create(ctx, signer); e != nil {
			return nil, time.Time{}, e
		}
	} else if err != nil {
		return nil, time.Time{}, err
	}
	if signer.Labels["ioc.cisco.com/installation"] != hash([]byte(r.Config.Installation))[:20] {
		return nil, time.Time{}, fmt.Errorf("signer ownership differs")
	}
	material := &corev1.Secret{}
	key = types.NamespacedName{Namespace: r.Config.Namespace, Name: shadiMaterialName(b.GetName(), p.Generation)}
	if err := r.Get(ctx, key, material); err == nil {
		if material.Labels[ownerLabel] != b.GetName() || material.Immutable == nil || !*material.Immutable {
			return nil, time.Time{}, fmt.Errorf("generation ownership differs")
		}
		expiry, e := time.Parse(time.RFC3339Nano, material.Annotations["expires-at"])
		if e != nil {
			return nil, time.Time{}, e
		}
		files := map[string][]byte{}
		for name, raw := range material.Data {
			files[strings.ReplaceAll(name, "__", "/")] = raw
		}
		return files, expiry, nil
	} else if !apierrors.IsNotFound(err) {
		return nil, time.Time{}, err
	}
	files, expiry, err := reconciler.IssueSHADiArtifacts(p, opts, signer.Data["ca.crt"], signer.Data["ca.key"], activation)
	if err != nil {
		return nil, time.Time{}, err
	}
	data := map[string][]byte{}
	for name, raw := range files {
		if name == "compose.override.json" {
			continue
		}
		data[strings.ReplaceAll(name, "/", "__")] = raw
	}
	material = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{ownerLabel: b.GetName()}, Annotations: map[string]string{"issued-at": time.Now().UTC().Format(time.RFC3339Nano), "expires-at": expiry.UTC().Format(time.RFC3339Nano)}}, Immutable: boolPointer(true), Data: data}
	return files, expiry, r.Create(ctx, material)
}

func (r *Reconciler) publishSHADiDirectory(ctx context.Context, namespace, binding, generation, host, prefix string, files map[string][]byte) error {
	if prefix != "verifier/" {
		return fmt.Errorf("SHADi host credentials require protected per-Pod installation")
	}
	data, public := map[string][]byte{}, map[string]string{}
	for path, raw := range files {
		if strings.HasPrefix(path, prefix) {
			name := strings.TrimPrefix(path, prefix)
			if name == "config.json" || name == "host.json" || name == "mcp.json" {
				public[name] = string(raw)
			} else {
				data[name] = raw
			}
		}
	}
	if len(data) == 0 || len(public) == 0 {
		return fmt.Errorf("incomplete SHADi generated directory")
	}
	meta := metav1.ObjectMeta{Name: shadiDirectoryName(binding, generation, host), Namespace: namespace, Labels: map[string]string{ownerLabel: binding}, Annotations: map[string]string{hashAnnotation: generation}}
	for _, object := range []client.Object{&corev1.Secret{ObjectMeta: meta, Data: data, Immutable: boolPointer(true)}, &corev1.ConfigMap{ObjectMeta: meta, Data: public, Immutable: boolPointer(true)}} {
		if err := r.upsertSHADiObject(ctx, object, binding); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reconciler) upsertSHADiObject(ctx context.Context, desired client.Object, binding string) error {
	existing := desired.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if existing.GetLabels()[ownerLabel] != binding {
		return fmt.Errorf("SHADi resource ownership collision")
	}
	before := existing.DeepCopyObject().(client.Object)
	switch value := existing.(type) {
	case *appsv1.Deployment:
		value.Spec = desired.(*appsv1.Deployment).Spec
	case *corev1.Service:
		d := desired.(*corev1.Service)
		value.Spec.Selector = d.Spec.Selector
		value.Spec.Ports = d.Spec.Ports
	case *corev1.Secret:
		if !reflect.DeepEqual(value.Data, desired.(*corev1.Secret).Data) {
			return fmt.Errorf("immutable SHADi credential drift")
		}
	case *corev1.ConfigMap:
		if !reflect.DeepEqual(value.Data, desired.(*corev1.ConfigMap).Data) {
			return fmt.Errorf("immutable SHADi configuration drift")
		}
	case *networkingv1.NetworkPolicy:
		value.Spec = desired.(*networkingv1.NetworkPolicy).Spec
	}
	if reflect.DeepEqual(existing, before) {
		return nil
	}
	return r.Patch(ctx, existing, client.MergeFrom(before))
}

// Read only public topology settings. Secret values never enter desired state,
// hashes, generated ConfigMaps, or diagnostics.
func (r *Reconciler) canonicalSHADiSettings(ctx context.Context, dep *appsv1.Deployment) (map[string]string, error) {
	allowed := func(k string) bool {
		return supportedSettings[k] || k == "SHADI_HOST_SERVICE" || k == "SHADI_RECEIVER_SERVICE" || k == "SHADI_MCP_HOST_SERVICE" || k == "SHADI_MCP_TOOLS" || k == "SHADI_PUBLIC_INGRESS_PORT" || k == "MCP_SERVER_HOST"
	}
	result := map[string]string{}
	add := func(k, v string) error {
		if !allowed(k) {
			return nil
		}
		if old, ok := result[k]; ok && old != v {
			return fmt.Errorf("conflicting SHADi setting")
		}
		result[k] = v
		return nil
	}
	owned := map[string]bool{}
	_ = json.Unmarshal([]byte(dep.Spec.Template.Annotations[shadiContainersAnnotation]), &owned)
	for _, container := range dep.Spec.Template.Spec.Containers {
		if owned[container.Name] || container.Name == "istio-proxy" {
			continue
		}
		for _, from := range container.EnvFrom {
			if from.ConfigMapRef == nil {
				if from.SecretRef != nil {
					return nil, fmt.Errorf("opaque envFrom cannot establish topology")
				}
				continue
			}
			cm := &corev1.ConfigMap{}
			if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: from.ConfigMapRef.Name}, cm); err != nil {
				return nil, err
			}
			for k, v := range cm.Data {
				if err := add(from.Prefix+k, v); err != nil {
					return nil, err
				}
			}
		}
		for _, env := range container.Env {
			if !allowed(env.Name) {
				continue
			}
			value := env.Value
			if env.ValueFrom != nil {
				ref := env.ValueFrom.ConfigMapKeyRef
				if ref == nil {
					return nil, fmt.Errorf("topology requires literal or ConfigMap value")
				}
				cm := &corev1.ConfigMap{}
				if err := r.Get(ctx, types.NamespacedName{Namespace: dep.Namespace, Name: ref.Name}, cm); err != nil {
					return nil, err
				}
				var ok bool
				value, ok = cm.Data[ref.Key]
				if !ok {
					return nil, fmt.Errorf("topology ConfigMap key absent")
				}
			}
			if err := add(env.Name, value); err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

func (r *Reconciler) canonicalSHADiModel(ctx context.Context, namespace string, ids reconciler.IdentityConfig, binding string) (reconciler.ComposeModel, map[string]*appsv1.Deployment, map[string]reconciler.WorkloadIdentity, error) {
	model := reconciler.ComposeModel{Name: namespace, Services: map[string]reconciler.ComposeService{binding + "-verifier": {Environment: map[string]string{}}}}
	deps := map[string]*appsv1.Deployment{}
	members := map[string]reconciler.WorkloadIdentity{}
	for _, member := range ids.Workloads {
		name, err := canonicalWorkloadName(member.Reference, namespace)
		if err != nil {
			return model, nil, nil, err
		}
		dep := &appsv1.Deployment{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, dep); err != nil {
			return model, nil, nil, err
		}
		if dep.UID == "" || dep.DeletionTimestamp != nil {
			return model, nil, nil, fmt.Errorf("workload owner unavailable")
		}
		deps[name] = dep
		members[name] = member
		settings, err := r.canonicalSHADiSettings(ctx, dep)
		if err != nil {
			return model, nil, nil, err
		}
		model.Services[name] = reconciler.ComposeService{Environment: settings, NetworkMode: "pod:" + string(dep.UID)}
	}
	policies := &networkingv1.NetworkPolicyList{}
	if err := r.List(ctx, policies, client.InNamespace(namespace)); err != nil {
		return model, nil, nil, err
	}
	for _, policy := range policies.Items {
		if policy.Labels[ownerLabel] == binding || len(policy.Spec.Ingress) == 0 {
			continue
		}
		selector, err := metav1.LabelSelectorAsSelector(&policy.Spec.PodSelector)
		if err != nil {
			return model, nil, nil, err
		}
		for _, dep := range deps {
			if selector.Matches(labels.Set(dep.Spec.Template.Labels)) {
				return model, nil, nil, fmt.Errorf("foreign ingress policy could expose an unmediated backend")
			}
		}
	}
	services := &corev1.ServiceList{}
	if err := r.List(ctx, services, client.InNamespace(namespace)); err != nil {
		return model, nil, nil, err
	}
	// A Service selector must identify exactly one declared physical owner. Names
	// select only local resources; they never match CFN display names.
	resolve := func(raw string) (string, int, string, error) {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", 0, "", fmt.Errorf("supported local HTTP endpoint required")
		}
		serviceName := strings.TrimSuffix(u.Hostname(), ".")
		for _, suffix := range []string{"." + namespace + ".svc.cluster.local", "." + namespace + ".svc", "." + namespace} {
			serviceName = strings.TrimSuffix(serviceName, suffix)
		}
		if strings.Contains(serviceName, ".") {
			return "", 0, "", fmt.Errorf("cross-scope SHADi endpoint")
		}
		var service *corev1.Service
		for i := range services.Items {
			if services.Items[i].Name == serviceName {
				service = &services.Items[i]
			}
		}
		if service == nil || len(service.Spec.Selector) == 0 || service.Spec.ExternalName != "" {
			return "", 0, "", fmt.Errorf("selected local Service required")
		}
		owner := ""
		for name, dep := range deps {
			if labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(dep.Spec.Template.Labels)) {
				if owner != "" {
					return "", 0, "", fmt.Errorf("ambiguous Service owner")
				}
				owner = name
			}
		}
		if owner == "" {
			return "", 0, "", fmt.Errorf("Service owner is not declared")
		}
		port := 80
		if u.Port() != "" {
			port, err = strconv.Atoi(u.Port())
			if err != nil {
				return "", 0, "", err
			}
		}
		target := 0
		for _, p := range service.Spec.Ports {
			if int(p.Port) != port {
				continue
			}
			if p.Protocol != "" && p.Protocol != corev1.ProtocolTCP {
				return "", 0, "", fmt.Errorf("only TCP HTTP ports supported")
			}
			target = int(p.TargetPort.IntVal)
			if p.TargetPort.StrVal != "" {
				for _, c := range deps[owner].Spec.Template.Spec.Containers {
					for _, cp := range c.Ports {
						if cp.Name == p.TargetPort.StrVal {
							target = int(cp.ContainerPort)
						}
					}
				}
			}
			if target == 0 {
				target = port
			}
		}
		if target < 1 || target > 65535 {
			return "", 0, "", fmt.Errorf("Service target port absent")
		}
		slices := &discoveryv1.EndpointSliceList{}
		if err := r.List(ctx, slices, client.InNamespace(namespace), client.MatchingLabels{discoveryv1.LabelServiceName: service.Name}); err != nil {
			return "", 0, "", err
		}
		for _, slice := range slices.Items {
			for _, endpoint := range slice.Endpoints {
				if endpoint.TargetRef == nil || endpoint.TargetRef.Kind != "Pod" || endpoint.TargetRef.Namespace != "" && endpoint.TargetRef.Namespace != namespace {
					return "", 0, "", fmt.Errorf("unqualified Service endpoint")
				}
				pod := &corev1.Pod{}
				if err := r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: endpoint.TargetRef.Name}, pod); err != nil {
					return "", 0, "", err
				}
				if endpoint.TargetRef.UID != "" && endpoint.TargetRef.UID != pod.UID {
					return "", 0, "", fmt.Errorf("replaced Service endpoint")
				}
				if err := r.validateLocalPodOwner(ctx, *pod, deps[owner]); err != nil {
					return "", 0, "", err
				}
				for _, ip := range endpoint.Addresses {
					found := false
					for _, actual := range pod.Status.PodIPs {
						if ip == actual.IP {
							found = true
						}
					}
					if !found {
						return "", 0, "", fmt.Errorf("Service endpoint address differs")
					}
				}
			}
		}
		return owner, target, u.EscapedPath(), nil
	}
	// Synthesize only host recipes selected by the application's declared IPC and
	// executor integration. Private emptyDir mounts are verified again on live Pods.
	for name, app := range model.Services {
		if deps[name] == nil {
			continue
		}
		add := func(host, role string, port int) error {
			if !safeName(host) || host == name || model.Services[host].Environment != nil {
				return fmt.Errorf("host service collision")
			}
			env := map[string]string{"SHADI_LISTEN_PORT": strconv.Itoa(port)}
			if role == "client" || role == "server" {
				env["MCP_ROLE"] = role
			} else {
				env["HOST_ROLE"] = role
			}
			volume := "shadi-" + hash([]byte(host))[:12]
			target := "/run/host"
			if role == "client" {
				target = "/run/mcp"
			}
			h := reconciler.ComposeService{Environment: env, NetworkMode: app.NetworkMode}
			if role == "ingress" || role == "client" {
				h.Volumes = []reconciler.VolumeMount{{Type: "volume", Source: volume, Target: "/run/host"}}
				app.Volumes = append(app.Volumes, reconciler.VolumeMount{Type: "volume", Source: volume, Target: target})
			}
			model.Services[host] = h
			return nil
		}
		if host := app.Environment["SHADI_HOST_SERVICE"]; host != "" {
			role := "http-executor"
			if app.Environment["A2A_HTTP_URLS"] != "" || app.Environment["SHADI_RECEIVER_SERVICE"] != "" {
				role = "ingress"
			}
			if err := add(host, role, 46357); err != nil {
				return model, nil, nil, err
			}
		}
		if host := app.Environment["SHADI_RECEIVER_SERVICE"]; host != "" {
			if err := add(host, "http-executor", 46358); err != nil {
				return model, nil, nil, err
			}
		}
		if host := app.Environment["SHADI_MCP_HOST_SERVICE"]; host != "" {
			role := "client"
			if members[name].Kind == reconciler.MCPResource {
				role = "server"
			}
			if err := add(host, role, 46357); err != nil {
				return model, nil, nil, err
			}
		}
		model.Services[name] = app
	}
	for name := range deps {
		app := model.Services[name]
		if raw := app.Environment["A2A_HTTP_URLS"]; raw != "" {
			var peers map[string]string
			if json.Unmarshal([]byte(raw), &peers) != nil {
				return model, nil, nil, fmt.Errorf("invalid A2A connection map")
			}
			for alias, raw := range peers {
				owner, port, path, err := resolve(raw)
				if err != nil {
					return model, nil, nil, err
				}
				if members[owner].Kind != reconciler.AgentResource {
					return model, nil, nil, fmt.Errorf("A2A destination is not an agent")
				}
				endpoint := "http://" + owner + ":" + strconv.Itoa(port) + path
				peers[alias] = endpoint
				target := model.Services[owner]
				host := target.Environment["SHADI_RECEIVER_SERVICE"]
				if host == "" {
					host = target.Environment["SHADI_HOST_SERVICE"]
				}
				h := model.Services[host]
				if h.Environment == nil {
					return model, nil, nil, fmt.Errorf("destination executor absent")
				}
				h.Environment["HOST_EXECUTOR_URL"] = endpoint
				model.Services[host] = h
			}
			raw, _ := json.Marshal(peers)
			app.Environment["A2A_HTTP_URLS"] = string(raw)
		}
		if raw := app.Environment["MCP_SERVER_URL"]; raw != "" && members[name].Kind == reconciler.AgentResource {
			owner, port, path, err := resolve(raw)
			if err != nil {
				return model, nil, nil, err
			}
			if members[owner].Kind != reconciler.MCPResource {
				return model, nil, nil, fmt.Errorf("MCP destination has wrong kind")
			}
			app.Environment["MCP_SERVER_URL"] = "http://" + owner + ":" + strconv.Itoa(port) + path
		}
		model.Services[name] = app
	}
	return model, deps, members, nil
}

func shadiProjection(name, host string) (corev1.Volume, corev1.VolumeMount) {
	mode := int32(0440)
	return corev1.Volume{Name: "shadi-cred-" + hash([]byte(host))[:10], VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{Secret: &corev1.SecretProjection{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}}}}}, corev1.VolumeMount{Name: "shadi-cred-" + hash([]byte(host))[:10], MountPath: "/credentials", ReadOnly: true}
}
func shadiContainerSecurity() *corev1.SecurityContext {
	uid := int64(65532)
	return &corev1.SecurityContext{RunAsNonRoot: boolPointer(true), RunAsUser: &uid, AllowPrivilegeEscalation: boolPointer(false), ReadOnlyRootFilesystem: boolPointer(true), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
}
func setSHADiEnv(container *corev1.Container, values map[string]string) {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		next := corev1.EnvVar{Name: key, Value: values[key]}
		found := false
		for i, env := range container.Env {
			if env.Name == key {
				container.Env[i] = next
				found = true
			}
		}
		if !found {
			container.Env = append(container.Env, next)
		}
	}
}
func addSHADiVolume(pod *corev1.PodSpec, volume corev1.Volume) error {
	for _, old := range pod.Volumes {
		if old.Name == volume.Name {
			if !reflect.DeepEqual(old, volume) {
				return fmt.Errorf("protected SHADi volume collision")
			}
			return nil
		}
	}
	pod.Volumes = append(pod.Volumes, volume)
	return nil
}

func canonicalSHADiTemplate(dep *appsv1.Deployment, identity reconciler.WorkloadIdentity, mas, binding string, plan reconciler.HTTPPlan, images map[string]string) (*appsv1.Deployment, error) {
	next := dep.DeepCopy()
	pod := &next.Spec.Template.Spec
	if pod.HostNetwork || pod.HostPID || pod.HostIPC || pod.ShareProcessNamespace != nil && *pod.ShareProcessNamespace {
		return nil, fmt.Errorf("shared host/process namespace not supported")
	}
	for _, v := range pod.Volumes {
		if v.HostPath != nil {
			return nil, fmt.Errorf("host mounts not supported")
		}
	}
	if next.Spec.Template.Annotations == nil {
		next.Spec.Template.Annotations = map[string]string{}
	}
	prior := map[string]bool{}
	if raw := next.Spec.Template.Annotations[shadiContainersAnnotation]; raw != "" && json.Unmarshal([]byte(raw), &prior) != nil {
		return nil, fmt.Errorf("invalid owned host ledger")
	}
	// Credential projections from an older immutable generation are replaced only
	// after the old binding has been revoked by the caller.
	volumes := pod.Volumes[:0]
	for _, v := range pod.Volumes {
		if !strings.HasPrefix(v.Name, "shadi-cred-") {
			volumes = append(volumes, v)
		}
	}
	pod.Volumes = volumes
	apps := []corev1.Container{}
	for _, container := range pod.Containers {
		if prior[container.Name] {
			continue
		}
		if container.Name == "istio-proxy" {
			return nil, fmt.Errorf("SHADi workload must not share an independently managed Istio adapter")
		}
		if container.SecurityContext != nil && container.SecurityContext.Privileged != nil && *container.SecurityContext.Privileged {
			return nil, fmt.Errorf("privileged application cannot protect host credentials")
		}
		apps = append(apps, container)
	}
	pod.Containers = apps
	inits := pod.InitContainers[:0]
	for _, init := range pod.InitContainers {
		owned := false
		for host := range prior {
			if init.Name == shadiInitName(host) {
				owned = true
			}
		}
		if !owned {
			inits = append(inits, init)
		}
	}
	pod.InitContainers = inits
	for _, init := range pod.InitContainers {
		guard := identity.Kind == reconciler.MCPResource && digestImage.MatchString(images["MCP_GUARD_IMAGE"]) && validMCPGuard(init, images["MCP_GUARD_IMAGE"])
		if init.SecurityContext != nil && (init.SecurityContext.Privileged != nil && *init.SecurityContext.Privileged || init.SecurityContext.Capabilities != nil && len(init.SecurityContext.Capabilities.Add) > 0) && !guard {
			return nil, fmt.Errorf("unqualified privileged initializer")
		}
		for _, mount := range init.VolumeMounts {
			if strings.HasPrefix(mount.Name, "shadi-cred-") || mount.Name == "ioc-api" {
				return nil, fmt.Errorf("foreign initializer cannot mount trusted credentials")
			}
		}
	}
	if err := patchCanonicalEnvironment(next, identity, mas); err != nil {
		return nil, err
	}
	owned := map[string]bool{}
	for _, key := range shadiHostKeys(plan) {
		h := plan.SHADi.Hosts[key]
		if h.Workload != dep.Name {
			continue
		}
		for _, app := range pod.Containers {
			if app.Name == key {
				return nil, fmt.Errorf("trusted host container name already used")
			}
		}
		owned[key] = true
		image := images["SHADI_HOST_IMAGE"]
		if h.Role == "client" || h.Role == "server" {
			image = images["SHADI_MCP_HOST_IMAGE"]
		}
		container := corev1.Container{Name: key, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, SecurityContext: shadiContainerSecurity(), TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile}
		env := map[string]string{"MAS_ID": mas, "WORKSPACE": "default"}
		if identity.Kind == reconciler.AgentResource {
			env["AGENT_ID"] = identity.AgentID
		} else {
			env["MCP_SERVER_ID"] = identity.MCPServerID
		}
		if h.Role == "client" || h.Role == "server" {
			env["MCP_ROLE"] = h.Role
		} else {
			env["HOST_ROLE"] = h.Role
			if h.Executor != "" {
				env["HOST_EXECUTOR_URL"] = h.Executor
			}
		}
		setSHADiEnv(&container, env)
		volume, mount := shadiProjection(shadiDirectoryName(binding, plan.Generation, key), key)
		volume.VolumeSource = corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
		pod.Volumes = append(pod.Volumes, volume)
		initializer := corev1.Container{Name: shadiInitName(key), Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{"python3", "-c", shadiCredentialWait}, SecurityContext: shadiContainerSecurity(), TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile, VolumeMounts: []corev1.VolumeMount{{Name: volume.Name, MountPath: "/credentials"}}}
		pod.InitContainers = append(pod.InitContainers, initializer)
		container.VolumeMounts = append(container.VolumeMounts, mount, corev1.VolumeMount{Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}, corev1.VolumeMount{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true})
		temp := corev1.Volume{Name: "shadi-tmp-" + hash([]byte(key))[:10], VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}
		if err := addSHADiVolume(pod, temp); err != nil {
			return nil, err
		}
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: temp.Name, MountPath: "/tmp"})
		if h.Role == "ingress" || h.Role == "client" {
			volume := corev1.Volume{Name: "shadi-" + hash([]byte(key))[:12], VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}
			if err := addSHADiVolume(pod, volume); err != nil {
				return nil, err
			}
			container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: volume.Name, MountPath: "/run/host"})
			target := "/run/host"
			if h.Role == "client" {
				target = "/run/mcp"
			}
			for i := range pod.Containers {
				found := false
				for _, m := range pod.Containers[i].VolumeMounts {
					if m.MountPath == target {
						if m.Name != volume.Name {
							return nil, fmt.Errorf("application IPC path collision")
						}
						found = true
					}
				}
				if !found {
					pod.Containers[i].VolumeMounts = append(pod.Containers[i].VolumeMounts, corev1.VolumeMount{Name: volume.Name, MountPath: target})
				}
			}
		}
		if h.Role == "ingress" {
			container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"python3", "-c", "from pathlib import Path; assert Path('/tmp/ready').is_file()"}}}, PeriodSeconds: 2, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3}
		} else if h.Role == "client" {
			container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"python3", "-c", "from pathlib import Path; assert Path('/run/host/mcp.sock').is_socket()"}}}, PeriodSeconds: 2, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3}
		} else {
			port := h.ListenPort
			if port == 0 {
				port = 46357
			}
			container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt(port)}}, PeriodSeconds: 2, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3}
		}
		pod.Containers = append(pod.Containers, container)
	}
	for i := range pod.Containers {
		if !owned[pod.Containers[i].Name] {
			setSHADiEnv(&pod.Containers[i], plan.Workloads[dep.Name].Environment)
		}
	}
	raw, _ := json.Marshal(owned)
	next.Spec.Template.Annotations[shadiContainersAnnotation] = string(raw)
	next.Spec.Template.Annotations[hashAnnotation] = plan.Generation
	next.Spec.Template.Annotations["sidecar.istio.io/inject"] = "false"
	if next.Spec.Template.Labels == nil {
		next.Spec.Template.Labels = map[string]string{}
	}
	if owner := next.Spec.Template.Labels[ownerLabel]; owner != "" && owner != binding {
		return nil, fmt.Errorf("workload already bound")
	}
	next.Spec.Template.Labels[ownerLabel] = binding
	if pod.ServiceAccountName == "" || pod.ServiceAccountName == "default" {
		pod.ServiceAccountName = binding + "-" + hash([]byte(dep.Name))[:8]
	}
	for _, volume := range canonicalSHADiAPIVolumes() {
		if err := addSHADiVolume(pod, volume); err != nil {
			return nil, err
		}
	}
	pod.AutomountServiceAccountToken = boolPointer(false)
	group := int64(65532)
	if pod.SecurityContext == nil {
		pod.SecurityContext = &corev1.PodSecurityContext{}
	}
	if pod.SecurityContext.FSGroup != nil && *pod.SecurityContext.FSGroup != group {
		return nil, fmt.Errorf("incompatible credential group")
	}
	pod.SecurityContext.FSGroup = &group
	sort.Slice(pod.Volumes, func(i, j int) bool { return pod.Volumes[i].Name < pod.Volumes[j].Name })
	return next, nil
}

func canonicalSHADiVerifier(namespace, binding string, plan reconciler.HTTPPlan, runtime map[string]string) *appsv1.Deployment {
	replicas := int32(1)
	uid := int64(65532)
	tokenExpiration := int64(600)
	mode := int32(0440)
	labels := map[string]string{ownerLabel: binding, "ioc.cisco.com/shadi-role": "verifier"}
	container := corev1.Container{Name: "verifier", Image: runtime["SHADI_VERIFIER_IMAGE"], ImagePullPolicy: corev1.PullIfNotPresent, SecurityContext: shadiContainerSecurity(), TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile}
	values := map[string]string{}
	for key, value := range runtime {
		if strings.HasPrefix(key, "CF_ENFORCEMENT_") || strings.HasPrefix(key, "AUDIT_") || key == "MAX_MEDIATED_BODY_BYTES" || key == "ENFORCEMENT_FAILURE_POSTURE" || key == "LOG_FORMAT" || key == "LOG_LEVEL" {
			values[key] = value
		}
	}
	for key, value := range plan.SHADi.Verifier.Environment {
		values[key] = value
	}
	setSHADiEnv(&container, values)
	volume, mount := shadiProjection(shadiDirectoryName(binding, plan.Generation, "verifier"), "verifier")
	container.VolumeMounts = []corev1.VolumeMount{mount, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}, {Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}}
	container.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/ioc-shadi-verifier", "--healthcheck"}}}, PeriodSeconds: 2, TimeoutSeconds: 2, SuccessThreshold: 1, FailureThreshold: 3}
	return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: binding + "-verifier", Namespace: namespace, Labels: labels}, Spec: appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: labels}, Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: map[string]string{hashAnnotation: plan.Generation, "sidecar.istio.io/inject": "false"}}, Spec: corev1.PodSpec{ServiceAccountName: binding + "-verifier", AutomountServiceAccountToken: boolPointer(false), SecurityContext: &corev1.PodSecurityContext{RunAsNonRoot: boolPointer(true), RunAsUser: &uid, RunAsGroup: &uid, FSGroup: &uid}, Containers: []corev1.Container{container}, Volumes: []corev1.Volume{volume, {Name: "ioc-api", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token", ExpirationSeconds: &tokenExpiration}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "kube-root-ca.crt"}, Items: []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}}}}}}}, {Name: "ioc-pod", VolumeSource: corev1.VolumeSource{DownwardAPI: &corev1.DownwardAPIVolumeSource{DefaultMode: &mode, Items: []corev1.DownwardAPIVolumeFile{{Path: "uid", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.uid"}}}}}}}}}}}
}

func (r *Reconciler) ensureSHADiNetworkPolicy(ctx context.Context, namespace, binding string) error {
	tcp := corev1.ProtocolTCP
	// Only trusted transport/verifier listeners are reachable between the selected
	// MAS Pods. HTTP executors use loopback and cannot be reached through the old
	// application Service. Egress remains the existing installation policy.
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: binding, Namespace: namespace, Labels: map[string]string{ownerLabel: binding}}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{ownerLabel: binding}}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{ownerLabel: binding}}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: intstrPointer(8443)}, {Protocol: &tcp, Port: intstrPointer(46357)}, {Protocol: &tcp, Port: intstrPointer(46358)}}}}}}
	return r.upsertSHADiObject(ctx, policy, binding)
}
func intstrPointer(port int) *intstr.IntOrString { value := intstr.FromInt(port); return &value }

func (r *Reconciler) qualifyCanonicalSHADi(ctx context.Context, binding string, plan reconciler.HTTPPlan, deps map[string]*appsv1.Deployment, verifier *appsv1.Deployment) (map[string][]string, bool, error) {
	grant := map[string][]string{}
	owners := map[string]string{}
	expected := map[string]*appsv1.Deployment{}
	for name := range deps {
		dep := &appsv1.Deployment{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: verifier.Namespace, Name: name}, dep); err != nil {
			return nil, false, err
		}
		if !matchingSHADiTemplate(dep.Spec.Template, deps[name].Spec.Template) {
			return nil, false, nil
		}
		expected[name] = dep
	}
	actualVerifier := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(verifier), actualVerifier); err != nil {
		return nil, false, err
	}
	if !matchingSHADiTemplate(actualVerifier.Spec.Template, verifier.Spec.Template) {
		return nil, false, nil
	}
	expected[actualVerifier.Name] = actualVerifier
	for _, dep := range expected {
		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		if desired < 1 || dep.Status.ObservedGeneration < dep.Generation || dep.Status.UpdatedReplicas != desired || dep.Status.ReadyReplicas != desired || dep.Status.AvailableReplicas != desired {
			return nil, false, nil
		}
		pods := &corev1.PodList{}
		if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels(dep.Spec.Selector.MatchLabels)); err != nil {
			return nil, false, err
		}
		qualified := int32(0)
		for _, pod := range pods.Items {
			if pod.DeletionTimestamp != nil {
				continue
			}
			if pod.UID == "" || pod.Annotations[hashAnnotation] != plan.Generation || pod.Labels[ownerLabel] != binding || r.validateLocalPodOwner(ctx, pod, dep) != nil {
				return nil, false, nil
			}
			if pod.Spec.ServiceAccountName != dep.Spec.Template.Spec.ServiceAccountName || pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken || pod.Spec.HostNetwork || pod.Spec.HostPID || pod.Spec.HostIPC || pod.Spec.ShareProcessNamespace != nil && *pod.Spec.ShareProcessNamespace {
				return nil, false, nil
			}
			ready := map[string]bool{}
			for _, status := range pod.Status.ContainerStatuses {
				ready[status.Name] = status.Ready
			}
			if pod.Status.Phase != corev1.PodRunning {
				return nil, false, nil
			}
			if len(pod.Spec.Containers) != len(dep.Spec.Template.Spec.Containers) {
				return nil, false, nil
			}
			for _, container := range dep.Spec.Template.Spec.Containers {
				actual := (*corev1.Container)(nil)
				for i := range pod.Spec.Containers {
					if pod.Spec.Containers[i].Name == container.Name {
						actual = &pod.Spec.Containers[i]
					}
				}
				if actual == nil || !ready[container.Name] || actual.Image != container.Image || !reflect.DeepEqual(actual.Env, container.Env) || !reflect.DeepEqual(actual.VolumeMounts, container.VolumeMounts) {
					return nil, false, nil
				}
				isTrusted := container.Name == "verifier"
				for host := range plan.SHADi.Hosts {
					if host == container.Name {
						isTrusted = true
					}
				}
				if !isTrusted {
					for _, mount := range actual.VolumeMounts {
						if mount.Name == "ioc-api" || strings.HasPrefix(mount.Name, "shadi-cred-") {
							return nil, false, nil
						}
					}
				} else if !reflect.DeepEqual(actual.SecurityContext, container.SecurityContext) || !matchingSHADiExecution(*actual, container) {
					return nil, false, nil
				}
			}
			if len(pod.Spec.InitContainers) != len(dep.Spec.Template.Spec.InitContainers) {
				return nil, false, nil
			}
			for i, init := range dep.Spec.Template.Spec.InitContainers {
				if !equalSHADiInit(pod.Spec.InitContainers[i], init) {
					return nil, false, nil
				}
			}
			if !reflect.DeepEqual(pod.Spec.Volumes, dep.Spec.Template.Spec.Volumes) {
				return nil, false, nil
			}
			ips := []string{}
			for _, ip := range pod.Status.PodIPs {
				ips = append(ips, ip.IP)
			}
			if validateApprovedIPs(ips, pod.Status.PodIPs) != nil {
				return nil, false, nil
			}
			grant[string(pod.UID)] = ips
			owners[string(pod.UID)] = dep.Name
			qualified++
		}
		if qualified != desired {
			return nil, false, nil
		}
	}
	// Verify selected Services point only to qualified Pod UIDs/addresses. A ready
	// Deployment without matching EndpointSlices is not a serving receipt.
	serviceNames := []string{binding + "-verifier"}
	for host, h := range plan.SHADi.Hosts {
		if h.Role != "client" {
			serviceNames = append(serviceNames, host)
		}
	}
	for _, name := range serviceNames {
		expectedOwner := verifier.Name
		expectedPort := 8443
		if host, ok := plan.SHADi.Hosts[name]; ok {
			expectedOwner = host.Workload
			expectedPort = host.ListenPort
		}
		service := &corev1.Service{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: verifier.Namespace, Name: name}, service); err != nil {
			return nil, false, err
		}
		if service.Labels[ownerLabel] != binding || !reflect.DeepEqual(service.Spec.Selector, expected[expectedOwner].Spec.Selector.MatchLabels) || len(service.Spec.Ports) != 1 || int(service.Spec.Ports[0].Port) != expectedPort || service.Spec.Ports[0].TargetPort.IntVal != int32(expectedPort) {
			return nil, false, nil
		}
		slices := &discoveryv1.EndpointSliceList{}
		if err := r.List(ctx, slices, client.InNamespace(verifier.Namespace), client.MatchingLabels{discoveryv1.LabelServiceName: name}); err != nil {
			return nil, false, err
		}
		observed := 0
		for _, slice := range slices.Items {
			for _, endpoint := range slice.Endpoints {
				if endpoint.Conditions.Ready == nil || !*endpoint.Conditions.Ready || endpoint.TargetRef == nil || endpoint.TargetRef.Kind != "Pod" {
					return nil, false, nil
				}
				ips, ok := grant[string(endpoint.TargetRef.UID)]
				if !ok || owners[string(endpoint.TargetRef.UID)] != expectedOwner {
					return nil, false, nil
				}
				for _, ip := range endpoint.Addresses {
					found := false
					for _, actual := range ips {
						if actual == ip {
							found = true
						}
					}
					if !found {
						return nil, false, nil
					}
				}
				observed++
			}
		}
		if observed == 0 {
			return nil, false, nil
		}
	}
	return grant, true, nil
}

func shadiHostKeys(plan reconciler.HTTPPlan) []string {
	keys := make([]string, 0, len(plan.SHADi.Hosts))
	for key := range plan.SHADi.Hosts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func canonicalSHADiAPIVolumes() []corev1.Volume {
	expiration := int64(600)
	mode := int32(0440)
	return []corev1.Volume{{Name: "ioc-api", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token", ExpirationSeconds: &expiration}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "kube-root-ca.crt"}, Items: []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}}}}}}}, {Name: "ioc-pod", VolumeSource: corev1.VolumeSource{DownwardAPI: &corev1.DownwardAPIVolumeSource{DefaultMode: &mode, Items: []corev1.DownwardAPIVolumeFile{{Path: "uid", FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.uid"}}}}}}}
}

func (r *Reconciler) ensureSHADiRuntimeAccess(ctx context.Context, dep *appsv1.Deployment, binding string) error {
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" || sa == "default" {
		return fmt.Errorf("dedicated runtime ServiceAccount required")
	}
	deployments := &appsv1.DeploymentList{}
	if err := r.List(ctx, deployments, client.InNamespace(dep.Namespace)); err != nil {
		return err
	}
	for _, other := range deployments.Items {
		if other.Name != dep.Name && other.Spec.Template.Spec.ServiceAccountName == sa {
			return fmt.Errorf("trusted runtime ServiceAccount is shared")
		}
	}
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: binding + "-runtime", Namespace: dep.Namespace, Labels: map[string]string{ownerLabel: binding}}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{BindingGVK.Group}, Resources: []string{"mediationbindings"}, ResourceNames: []string{binding}, Verbs: []string{"get"}}}}
	rb := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: binding + "-runtime-" + hash([]byte(sa))[:8], Namespace: dep.Namespace, Labels: map[string]string{ownerLabel: binding}}, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: sa, Namespace: dep.Namespace}}}
	for _, desired := range []client.Object{role, rb} {
		existing := desired.DeepCopyObject().(client.Object)
		if err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing); apierrors.IsNotFound(err) {
			if err := r.Create(ctx, desired); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			if existing.GetLabels()[ownerLabel] != binding {
				return fmt.Errorf("runtime access ownership differs")
			}
			switch value := existing.(type) {
			case *rbacv1.Role:
				if !reflect.DeepEqual(value.Rules, role.Rules) {
					return fmt.Errorf("runtime Role privileges differ")
				}
			case *rbacv1.RoleBinding:
				if !reflect.DeepEqual(value.RoleRef, rb.RoleRef) || !reflect.DeepEqual(value.Subjects, rb.Subjects) {
					return fmt.Errorf("runtime RoleBinding privileges differ")
				}
			}
		}
	}
	return nil
}

func (r *Reconciler) ensureSHADiWorkloadPolicy(ctx context.Context, dep *appsv1.Deployment, binding string) error {
	tcp := corev1.ProtocolTCP
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: binding + "-workload-" + hash([]byte(dep.Name))[:8], Namespace: dep.Namespace, Labels: map[string]string{ownerLabel: binding}}, Spec: networkingv1.NetworkPolicySpec{PodSelector: *dep.Spec.Selector.DeepCopy(), PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{ownerLabel: binding}}}}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: intstrPointer(46357)}, {Protocol: &tcp, Port: intstrPointer(46358)}}}}}}
	return r.upsertSHADiObject(ctx, policy, binding)
}

// Compare applied protected configuration with the candidate, not merely with
// whatever a cached Deployment currently happens to contain.
func matchingSHADiTemplate(actual, wanted corev1.PodTemplateSpec) bool {
	for _, key := range []string{hashAnnotation, "ioc.cisco.com/shadi-physical-registry", shadiContainersAnnotation} {
		if actual.Annotations[key] != wanted.Annotations[key] {
			return false
		}
	}
	a, b := actual.Spec, wanted.Spec
	if a.ServiceAccountName != b.ServiceAccountName || a.AutomountServiceAccountToken == nil || *a.AutomountServiceAccountToken || !reflect.DeepEqual(a.Volumes, b.Volumes) || len(a.Containers) != len(b.Containers) || len(a.InitContainers) != len(b.InitContainers) {
		return false
	}
	for i, container := range b.Containers {
		candidate := a.Containers[i]
		if candidate.Name != container.Name || candidate.Image != container.Image || !reflect.DeepEqual(candidate.Env, container.Env) || !reflect.DeepEqual(candidate.VolumeMounts, container.VolumeMounts) || !reflect.DeepEqual(candidate.SecurityContext, container.SecurityContext) || !matchingSHADiExecution(candidate, container) {
			return false
		}
	}
	for i, container := range b.InitContainers {
		if !equalSHADiInit(a.InitContainers[i], container) {
			return false
		}
	}
	return true
}

// Execution may be rewritten by Pod admission independently of the Deployment.
// Compare every additional code-execution surface against the protected template;
// normalize only documented probe defaults applied by the Kubernetes API.
func matchingSHADiExecution(actual, expected corev1.Container) bool {
	return reflect.DeepEqual(actual.Command, expected.Command) && reflect.DeepEqual(actual.Args, expected.Args) &&
		reflect.DeepEqual(actual.EnvFrom, expected.EnvFrom) && actual.WorkingDir == expected.WorkingDir &&
		reflect.DeepEqual(actual.VolumeDevices, expected.VolumeDevices) && reflect.DeepEqual(actual.RestartPolicy, expected.RestartPolicy) &&
		reflect.DeepEqual(actual.Lifecycle, expected.Lifecycle) &&
		reflect.DeepEqual(normalizedSHADiProbe(actual.StartupProbe), normalizedSHADiProbe(expected.StartupProbe)) &&
		reflect.DeepEqual(normalizedSHADiProbe(actual.LivenessProbe), normalizedSHADiProbe(expected.LivenessProbe)) &&
		reflect.DeepEqual(normalizedSHADiProbe(actual.ReadinessProbe), normalizedSHADiProbe(expected.ReadinessProbe))
}
func normalizedSHADiProbe(value *corev1.Probe) *corev1.Probe {
	if value == nil {
		return nil
	}
	next := value.DeepCopy()
	if next.TimeoutSeconds == 0 {
		next.TimeoutSeconds = 1
	}
	if next.PeriodSeconds == 0 {
		next.PeriodSeconds = 10
	}
	if next.SuccessThreshold == 0 {
		next.SuccessThreshold = 1
	}
	if next.FailureThreshold == 0 {
		next.FailureThreshold = 3
	}
	if next.HTTPGet != nil {
		if next.HTTPGet.Path == "" {
			next.HTTPGet.Path = "/"
		}
		if next.HTTPGet.Scheme == "" {
			next.HTTPGet.Scheme = corev1.URISchemeHTTP
		}
	}
	return next
}
