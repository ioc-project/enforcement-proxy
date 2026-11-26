// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	activation "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/activation"
	statusreport "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/status"
	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

func TestCanonicalSHADiVerifierHasOnlyNameScopedRuntimeToken(t *testing.T) {
	r, _, plan, _, _, images := shadiFixture(t)
	verifier := fixture.CanonicalSHADiVerifier("team", "binding", plan, images)
	if err := kube.EnsureRuntimeAccess(context.Background(), r, verifier, "binding"); err != nil {
		t.Fatal(err)
	}
	role := &rbacv1.Role{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: "binding-runtime"}, role); err != nil {
		t.Fatal(err)
	}
	if len(role.Rules) != 1 || !reflect.DeepEqual(role.Rules[0].ResourceNames, []string{"binding"}) || !reflect.DeepEqual(role.Rules[0].Verbs, []string{"get"}) {
		t.Fatal("runtime grant is not binding-scoped")
	}
	mount := false
	for _, v := range verifier.Spec.Template.Spec.Volumes {
		if v.Name == "ioc-api" {
			mount = v.Projected != nil
		}
	}
	if !mount || verifier.Spec.Template.Spec.ServiceAccountName != "binding-verifier" {
		t.Fatal("missing dedicated verifier runtime token")
	}
}

type shadiInstallerFixture struct {
	calls       int
	directories []map[string][]byte
	err         error
}

func (p *shadiInstallerFixture) Check(context.Context, corev1.Pod, fixture.Release) (bool, bool, error) {
	return false, false, nil
}

func (p *shadiInstallerFixture) InstallSHADiCredentials(_ context.Context, _ corev1.Pod, _ string, files map[string][]byte) error {
	p.calls++
	p.directories = append(p.directories, files)
	return p.err
}

func shadiPhysicalFixture(t *testing.T, installer *shadiInstallerFixture) (*fixture.Reconciler, reconciler.HTTPPlan, reconciler.SHADiOptions, map[string]*appsv1.Deployment, map[string][]byte) {
	t.Helper()
	r, ids, plan, opts, deps, images := shadiFixture(t)
	ctx := context.Background()
	r.Probe = installer
	helper := filepath.Join(t.TempDir(), "identity")
	// Isolated fake identity helper exercises applier mechanics; crypto derivation
	// itself is tested against the actual pinned implementation by its adapter suite.
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf 'did:key:%s\\n' \"$2\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	opts.IdentityBinary = helper
	ca, key, err := reconciler.NewSHADiSigner(opts.Installation)
	if err != nil {
		t.Fatal(err)
	}
	signer := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "ioc-shadi-signer-" + fixture.Hash([]byte(opts.Installation))[:20], Namespace: r.Config.Namespace}, Data: map[string][]byte{"ca.crt": ca, "ca.key": key}}
	if err := r.Create(ctx, signer); err != nil {
		t.Fatal(err)
	}
	stable, _, err := reconciler.IssueSHADiArtifacts(plan, opts, ca, key, &runtimegate.Reference{Kubernetes: &runtimegate.KubernetesConfig{Namespace: "team", Binding: "binding", BindingUID: "binding-uid", Epoch: "installation:binding-uid", Generation: plan.Generation, PodUIDPath: "/uid", TokenPath: "/token", CAPath: "/ca"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range ids.Workloads {
		name, _ := kube.WorkloadName(member.Reference, "team")
		dep, err := fixture.CanonicalSHADiTemplate(deps[name], member, ids.MASID, "binding", plan, images)
		if err != nil {
			t.Fatal(err)
		}
		deps[name] = dep
		controller := true
		replicaSet := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: name + "-replicas", Namespace: "team", UID: types.UID(name + "-rs-uid"), OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: name, UID: dep.UID, Controller: &controller}}}}
		if err := r.Create(ctx, replicaSet); err != nil {
			t.Fatal(err)
		}
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name + "-pod", Namespace: "team", UID: types.UID(name + "-pod-uid"), Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: replicaSet.Name, UID: replicaSet.UID, Controller: &controller}}}, Spec: dep.Spec.Template.Spec}
		pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: dep.Spec.Template.Spec.InitContainers[1].Name, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
		fixture.SignGuardReceipt(t, pod)
		if err := r.Create(ctx, pod); err != nil {
			t.Fatal(err)
		}
	}
	return r, plan, opts, deps, stable
}

func TestCanonicalSHADiPhysicalCredentialsWaitForOwnedInitAndPersistReceipt(t *testing.T) {
	installer := &shadiInstallerFixture{}
	r, plan, opts, deps, stable := shadiPhysicalFixture(t, installer)
	ctx := context.Background()
	_, complete, err := fixture.ShadiRuntime(r).Physical(ctx, "binding", plan, opts, deps, stable)
	if err != nil {
		t.Fatal(err)
	}
	if complete || installer.calls != 2 {
		t.Fatalf("expected two private init installations and no activation: complete=%v calls=%d", complete, installer.calls)
	}
	if reflect.DeepEqual(installer.directories[0]["client.key"], installer.directories[1]["client.key"]) {
		t.Fatal("physical hosts reused an mTLS private key")
	}
	receipts := &corev1.SecretList{}
	if err := r.List(ctx, receipts, client.InNamespace(r.Config.Namespace), client.MatchingLabels{fixture.OwnerLabel: "binding"}); err != nil {
		t.Fatal(err)
	}
	if len(receipts.Items) != 2 {
		t.Fatal("physical receipts were not persisted")
	}
	for _, receipt := range receipts.Items {
		if receipt.Annotations["installed"] != "true" || receipt.Annotations["pod-uid"] == "" || receipt.Annotations["generation"] != plan.Generation {
			t.Fatal("physical receipt lost its generation/Pod UID")
		}
		var identity map[string]interface{}
		_ = json.Unmarshal([]byte(receipt.Annotations["identity"]), &identity)
		if !strings.Contains(identity["certificate_uri"].(string), "/pod/") {
			t.Fatal("physical certificate SAN lacks Pod UID")
		}
	}
}

type shadiRecoveryClient struct {
	client.Client
	deletePod func(context.Context, client.Object, ...client.DeleteOption) error
}

func (c shadiRecoveryClient) Delete(ctx context.Context, object client.Object, options ...client.DeleteOption) error {
	if _, ok := object.(*corev1.Pod); ok {
		return c.deletePod(ctx, object, options...)
	}
	return c.Client.Delete(ctx, object, options...)
}

func TestCanonicalSHADiLostCredentialAcknowledgementReplacesOnlyRevokedExactPod(t *testing.T) {
	ctx := context.Background()
	installer := &shadiInstallerFixture{err: errors.New("ready write completed but exec acknowledgement lost")}
	r, plan, opts, deps, stable := shadiPhysicalFixture(t, installer)
	registry, complete, err := fixture.ShadiRuntime(r).Physical(ctx, "binding", plan, opts, deps, stable)
	if err == nil || complete || len(registry) != 0 {
		t.Fatal("lost acknowledgement was accepted")
	}
	receipts := &corev1.SecretList{}
	if err := r.List(ctx, receipts, client.InNamespace(r.Config.Namespace), client.MatchingLabels{fixture.OwnerLabel: "binding"}); err != nil {
		t.Fatal(err)
	}
	if len(receipts.Items) != 1 {
		t.Fatal("expected one unacknowledged installation")
	}
	receipt := receipts.Items[0]
	var pod corev1.Pod
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace("team")); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range pods.Items {
		if string(candidate.UID) == receipt.Annotations["pod-uid"] {
			pod = candidate
		}
	}
	if pod.UID == "" {
		t.Fatal("receipt lost exact physical owner")
	}
	pod.Status.InitContainerStatuses[0].State = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}
	if err := r.Status().Update(ctx, &pod); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(&pod), &pod); err != nil {
		t.Fatal(err)
	}
	binding := fixture.Object(fixture.BindingGVK, "team", "binding")
	binding.SetUID("binding-uid")
	binding.Object["spec"] = map[string]interface{}{"configurationHash": plan.Generation}
	if err := r.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	binding.Object["status"] = map[string]interface{}{"runtimeGate": map[string]interface{}{"revoked": false, "pods": map[string]interface{}{string(pod.UID): []interface{}{"10.0.0.1"}}}}
	if err := r.Status().Update(ctx, binding); err != nil {
		t.Fatal(err)
	}
	base := r.Client
	deletes := 0
	conflict := true
	r.Client = shadiRecoveryClient{Client: base, deletePod: func(ctx context.Context, object client.Object, options ...client.DeleteOption) error {
		deletes++
		if err := base.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		if revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked"); !revoked {
			t.Fatal("Pod replacement preceded grant revocation")
		}
		deleteOptions := (&client.DeleteOptions{}).ApplyOptions(options)
		if object.GetUID() != pod.UID || deleteOptions.Preconditions == nil || deleteOptions.Preconditions.UID == nil || *deleteOptions.Preconditions.UID != pod.UID || deleteOptions.Preconditions.ResourceVersion == nil || *deleteOptions.Preconditions.ResourceVersion != pod.ResourceVersion {
			t.Fatal("Pod replacement lacks exact UID/RV preconditions")
		}
		if conflict {
			return apierrors.NewConflict(corev1.Resource("pods"), pod.Name, errors.New("concurrent Pod update"))
		}
		return base.Delete(ctx, object, options...)
	}}
	installer.err = nil
	owners := append([]metav1.OwnerReference(nil), pod.OwnerReferences...)
	pod.OwnerReferences[0].UID = "foreign-replica"
	if err := base.Update(ctx, &pod); err != nil {
		t.Fatal(err)
	}
	registry, complete, err = fixture.ShadiRuntime(r).Physical(ctx, "binding", plan, opts, deps, stable)
	if err != nil || complete || len(registry) != 0 || deletes != 0 {
		t.Fatal("unowned unacknowledged Pod was replaced or qualified")
	}
	pod.OwnerReferences = owners
	if err := base.Update(ctx, &pod); err != nil {
		t.Fatal(err)
	}
	registry, complete, err = fixture.ShadiRuntime(r).Physical(ctx, "binding", plan, opts, deps, stable)
	if err == nil || complete || len(registry) != 0 || deletes != 1 {
		t.Fatalf("expected safe replacement conflict, got complete=%v err=%v deletes=%d", complete, err, deletes)
	}
	if err := base.Get(ctx, client.ObjectKeyFromObject(&pod), &corev1.Pod{}); err != nil {
		t.Fatal("conflict deleted Pod")
	}
	conflict = false
	registry, complete, err = fixture.ShadiRuntime(r).Physical(ctx, "binding", plan, opts, deps, stable)
	if err != nil || complete || len(registry) != 0 || deletes != 2 {
		t.Fatalf("unacknowledged completed init did not recover: complete=%v err=%v deletes=%d", complete, err, deletes)
	}
	if err := base.Get(ctx, client.ObjectKeyFromObject(&pod), &corev1.Pod{}); !apierrors.IsNotFound(err) {
		t.Fatal("unacknowledged physical Pod retained")
	}
	if err := base.Get(ctx, client.ObjectKeyFromObject(&receipt), &receipt); err != nil || receipt.Annotations["installed"] == "true" {
		t.Fatal("exit0 was promoted to installation proof")
	}
	oldUID := pod.UID
	pod.UID, pod.ResourceVersion = oldUID+"-replacement", ""
	pod.Status.InitContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	fixture.SignGuardReceipt(t, &pod)
	if err := base.Create(ctx, &pod); err != nil {
		t.Fatal(err)
	}
	_, complete, err = fixture.ShadiRuntime(r).Physical(ctx, "binding", plan, opts, deps, stable)
	if err != nil || complete {
		t.Fatalf("replacement installation failed or prematurely qualified: %v", err)
	}
	if err := base.List(ctx, receipts, client.InNamespace(r.Config.Namespace), client.MatchingLabels{fixture.OwnerLabel: "binding"}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range receipts.Items {
		if item.Annotations["pod-uid"] == string(pod.UID) {
			found = item.Annotations["installed"] == "true" && item.Name != receipt.Name
			if reflect.DeepEqual(item.Data["client.key"], receipt.Data["client.key"]) {
				t.Fatal("replacement reused old physical credentials")
			}
		}
	}
	if !found {
		t.Fatal("replacement did not receive its own acknowledged physical receipt")
	}
	if err := base.List(ctx, pods, client.InNamespace("team")); err != nil {
		t.Fatal(err)
	}
	for i := range pods.Items {
		candidate := &pods.Items[i]
		candidate.Status.InitContainerStatuses[0].State = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}
		if err := base.Status().Update(ctx, candidate); err != nil {
			t.Fatal(err)
		}
	}
	registry, complete, err = fixture.ShadiRuntime(r).Physical(ctx, "binding", plan, opts, deps, stable)
	if err != nil || !complete || len(registry) != len(plan.SHADi.Hosts) {
		t.Fatalf("new acknowledged physical generation failed qualification: complete=%v err=%v", complete, err)
	}
}

func TestCanonicalSHADiReconcileStagesAllConsumersAndRemainsInactiveWithoutReceipts(t *testing.T) {
	r, ids, _, _, _, images := shadiFixture(t)
	ctx := context.Background()
	r.Probe = &shadiInstallerFixture{}
	helper := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf 'did:key:%s\\n' \"$2\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	runtime := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		t.Fatal(err)
	}
	for key, image := range images {
		runtime.Data[key] = image
	}
	runtime.Data["SHADI_IDENTITY_BINARY"] = helper
	if err := r.Update(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ids)
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "declared-warehouse", Namespace: r.Config.Namespace, UID: "source-uid", Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "shadi", "identity.yaml": string(raw)}}
	if err := r.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	name := "ioc-shadi-" + fixture.Hash([]byte(r.Config.Installation + "|team|" + string(source.UID)))[:20]
	binding := fixture.Object(fixture.BindingGVK, "team", name)
	binding.SetUID("binding-uid")
	binding.SetAnnotations(map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", fixture.CanonicalSourceAnnotation: source.Name, fixture.ShadiCredentialEpoch: "1"})
	binding.SetLabels(map[string]string{fixture.OwnerLabel: name})
	binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "pending"}
	if err := r.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: fixture.IdentityRequestPrefix + source.Name}}); err != nil {
		t.Fatal(err)
	}
	app := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: "team", Name: "agent"}, app); err != nil {
		t.Fatal(err)
	}
	if len(app.Spec.Template.Spec.InitContainers) != 2 || len(app.Spec.Template.Spec.Containers) != 2 {
		t.Fatal("trusted placement not staged")
	}
	before := app.Spec.Template.DeepCopy()
	if err := r.Get(ctx, client.ObjectKeyFromObject(source), source); err != nil {
		t.Fatal(err)
	}
	if source.Annotations["ioc.cisco.com/phase"] != "Prepared" {
		t.Fatal("source status does not reflect prepared SHADi binding")
	}
	source.Annotations["example.com/review-note"] = "metadata-only update"
	if err := r.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: fixture.IdentityRequestPrefix + source.Name}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(app), app); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &app.Spec.Template) {
		t.Fatal("no-op reconciliation changed staged workload")
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	rawStatus, _ := json.Marshal(binding.Object["status"])
	if !strings.Contains(string(rawStatus), `"phase":"Prepared"`) || !strings.Contains(string(rawStatus), `"revoked":true`) {
		t.Fatalf("generation activated without physical receipts: %s", rawStatus)
	}

	t.Run("expired credentials rotate after downtime", func(t *testing.T) {
		oldGeneration, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
		oldEpoch := binding.GetAnnotations()[fixture.ShadiCredentialEpoch]
		material := &corev1.Secret{}
		key := types.NamespacedName{
			Namespace: r.Config.Namespace,
			Name:      shadiruntime.MaterialName(binding.GetName(), oldGeneration),
		}
		if err := r.Get(ctx, key, material); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		material.Annotations["issued-at"] = now.Add(-2 * time.Hour).Format(time.RFC3339Nano)
		material.Annotations["expires-at"] = now.Add(-time.Hour).Format(time.RFC3339Nano)
		if err := r.Update(ctx, material); err != nil {
			t.Fatal(err)
		}

		fixture.CanonicalReconcile(t, r, source.Name)
		if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked")
		if !revoked || binding.GetAnnotations()[fixture.ShadiCredentialEpoch] == oldEpoch {
			t.Fatalf("expired credentials did not rotate with admission revoked: epoch=%q revoked=%t", binding.GetAnnotations()[fixture.ShadiCredentialEpoch], revoked)
		}

		fixture.CanonicalReconcile(t, r, source.Name)
		if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		generation, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
		revoked, _, _ = unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked")
		if generation == oldGeneration || !revoked {
			t.Fatalf("expected a new generation awaiting physical admission: generation=%q revoked=%t", generation, revoked)
		}
	})
}

func TestCanonicalSHADiGrantRequiresFreshAuthoritativeObservation(t *testing.T) {
	for _, scenario := range []string{"missing", "expired", "replaced", "binding-deleting", "current"} {
		t.Run(scenario, func(t *testing.T) {
			r, _, _, _, _, _ := shadiFixture(t)
			ctx := context.Background()
			source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "canonical", Namespace: r.Config.Namespace, UID: "source-uid"}, Data: map[string]string{"adapter": "shadi"}}
			if err := r.Create(ctx, source); err != nil {
				t.Fatal(err)
			}
			binding := fixture.Object(fixture.BindingGVK, "team", "shadi-binding")
			binding.SetUID("binding-uid")
			binding.Object["spec"] = map[string]interface{}{"configurationHash": "generation"}
			binding.Object["status"] = map[string]interface{}{"coverage": map[string]interface{}{"mediated": int64(3), "unsupported": []interface{}{"LLM/provider connections remain direct"}}}
			if err := r.Create(ctx, binding); err != nil {
				t.Fatal(err)
			}
			observedAt := time.Now()
			writer := &activation.Writer{Client: r, Config: r.Config}
			if scenario != "missing" {
				writer.Observation = &activation.Observation{Source: source.DeepCopy(), ObservedAt: observedAt}
			}
			if scenario == "expired" {
				writer.Observation.ObservedAt = time.Now().Add(-31 * time.Second)
			}
			if scenario == "replaced" {
				source.Data["identity.yaml"] = "replacement"
				if err := r.Update(ctx, source); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "binding-deleting" {
				deleting := metav1.Now()
				binding.SetDeletionTimestamp(&deleting)
			}
			err := writer.SHADi(ctx, source, binding, map[string][]string{"pod-uid": {"10.0.0.1"}}, false, "Active")
			if scenario != "current" {
				if err == nil {
					t.Fatal("stale or missing authoritative observation published Active")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if source.Annotations["ioc.cisco.com/phase"] != "Active" {
				t.Fatal("source status does not reflect active SHADi binding")
			}
			raw, _, _ := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
			expiry, _ := time.Parse(time.RFC3339Nano, raw["expires_at"].(string))
			if expiry.After(observedAt.Add(runtimegate.DefaultMaxLease)) {
				t.Fatal("lease extends beyond observed input")
			}
			coverage, _, _ := unstructured.NestedMap(binding.Object, "status", "coverage")
			if coverage["mediated"] != int64(3) {
				t.Fatal("SHADi coverage overwritten by Envoy profiles")
			}
		})
	}
}

func TestCanonicalDeletingIdentityRetiresBindingsBeforeFinalizerRemoval(t *testing.T) {
	for _, adapter := range []string{"envoy", "shadi"} {
		t.Run(adapter, func(t *testing.T) {
			r, c, _, source := fixture.CanonicalStageFixture(t)
			ctx := context.Background()
			binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			source.Data["adapter"] = adapter
			source.Finalizers = []string{"test.example/retain"}
			if err := c.Update(ctx, source); err != nil {
				t.Fatal(err)
			}
			if err := c.Delete(ctx, source); err != nil {
				t.Fatal(err)
			}
			fixture.CanonicalReconcile(t, r, source.Name)
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			phase, _, _ := unstructured.NestedString(binding.Object, "status", "phase")
			if phase != "Retired" {
				t.Fatalf("deleting source retained %s binding", phase)
			}
		})
	}
}

func TestCanonicalNamespaceMoveRetiresPreviousSameNamedWorkload(t *testing.T) {
	r, c, dep, source := fixture.CanonicalStageFixture(t)
	ctx := context.Background()
	binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
	r.Config.WorkloadNamespaces = append(r.Config.WorkloadNamespaces, "other")
	moved := dep.DeepCopy()
	if err := envoyadapter.RemoveTemplate(moved, binding.GetName()); err != nil {
		t.Fatal(err)
	}
	moved.ObjectMeta = metav1.ObjectMeta{Name: dep.Name, Namespace: "other", UID: "moved-owner"}
	if err := c.Create(ctx, moved); err != nil {
		t.Fatal(err)
	}
	source.Data["namespace"] = "other"
	desired := map[string]reconciler.WorkloadIdentity{"agent": {Reference: "kubernetes:other/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "canonical-src"}}
	raw, _ := json.Marshal(reconciler.IdentityConfig{Workspace: "default", MASID: "canonical-mas", Workloads: []reconciler.WorkloadIdentity{desired["agent"]}, ExternalDestinations: []reconciler.ExternalIdentity{{Setting: "OPENAI_BASE_URL", AgentID: "canonical-provider"}}})
	source.Data["identity.yaml"] = string(raw)
	if err := c.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: fixture.IdentityRequestPrefix + source.Name}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	phase, _, _ := unstructured.NestedString(binding.Object, "status", "phase")
	if phase != "Retired" {
		t.Fatalf("previous namespace binding retained phase %s", phase)
	}
}

func TestCanonicalOwnerReplacementRevokesOldPodsAndStagesFreshGeneration(t *testing.T) {
	for _, replace := range []string{"deployment", "source"} {
		t.Run(replace, func(t *testing.T) {
			r, c, dep, source := fixture.CanonicalStageFixture(t)
			ctx := context.Background()
			binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			binding.SetUID("binding-uid")
			oldHash, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
			if err := c.Update(ctx, binding); err != nil {
				t.Fatal(err)
			}
			_ = unstructured.SetNestedMap(binding.Object, map[string]interface{}{"epoch": "installation:binding-uid", "generation": oldHash, "revision": int64(1), "revoked": false, "expires_at": time.Now().Add(30 * time.Second).Format(time.RFC3339Nano), "pods": map[string]interface{}{"old-pod": []interface{}{"10.0.0.2"}}}, "status", "runtimeGate")
			if err := c.Status().Update(ctx, binding); err != nil {
				t.Fatal(err)
			}
			if replace == "deployment" {
				if err := c.Delete(ctx, dep); err != nil {
					t.Fatal(err)
				}
				dep.UID = "replacement-deployment"
				dep.ResourceVersion = ""
				if err := c.Create(ctx, dep); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := c.Delete(ctx, source); err != nil {
					t.Fatal(err)
				}
				source.UID = "replacement-source"
				source.ResourceVersion = ""
				if err := c.Create(ctx, source); err != nil {
					t.Fatal(err)
				}
			}
			fixture.CanonicalReconcile(t, r, source.Name)
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			actual, _, _ := unstructured.NestedString(binding.Object, "spec", "deploymentUID")
			owner, _, _ := unstructured.NestedString(binding.Object, "spec", "masUID")
			generation, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
			if actual != string(dep.UID) || owner != string(source.UID) || generation == oldHash {
				t.Fatal("replacement owner was not freshly staged")
			}
			gate, _, _ := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
			if gate["revoked"] != true {
				t.Fatal("replacement inherited old admission")
			}
			if pods, _ := gate["pods"].(map[string]interface{}); len(pods) != 0 {
				t.Fatal("old Pod grants survived owner replacement")
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
				t.Fatal(err)
			}
			r.Probe = fixture.NativeOnlyProbe{}
			controller := true
			rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "replacement-rs", Namespace: dep.Namespace, UID: "replacement-rs-uid", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: dep.Name, UID: dep.UID, Controller: &controller}}}}
			if err := c.Create(ctx, rs); err != nil {
				t.Fatal(err)
			}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "replacement-pod", Namespace: dep.Namespace, UID: "replacement-pod-uid", Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: *dep.Spec.Template.Spec.DeepCopy(), Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.3"}}, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
			pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "istio-proxy", SecurityContext: fixture.QualifiedProxyTestSecurityContext(), Image: r.Config.Release.ProxyImage, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "ioc-profile", MountPath: "/etc/sidecar/profile", ReadOnly: true}, {Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins", ReadOnly: true}, {Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}}})
			fixture.SignGuardReceipt(t, pod)
			if err := c.Create(ctx, pod); err != nil {
				t.Fatal(err)
			}
			fixture.CanonicalReconcile(t, r, source.Name)
			if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			gate, _, _ = unstructured.NestedMap(binding.Object, "status", "runtimeGate")
			pods, _ := gate["pods"].(map[string]interface{})
			if gate["revoked"] != false || len(pods) != 1 || pods[string(pod.UID)] == nil {
				t.Fatal("fresh replacement Pod did not qualify independently")
			}
		})
	}
}

func TestCanonicalReplacementCannotBorrowAnotherBindingTemplate(t *testing.T) {
	r, c, dep, source := fixture.CanonicalStageFixture(t)
	ctx := context.Background()
	binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	dep.UID = "replacement-owner"
	dep.ResourceVersion = ""
	dep.Spec.Template.Labels[fixture.OwnerLabel] = "another-binding"
	if err := c.Create(ctx, dep); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	gate, _, _ := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
	if gate["revoked"] != true {
		t.Fatal("conflicting replacement retained admission")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Template.Labels[fixture.OwnerLabel] != "another-binding" {
		t.Fatal("replacement stole another binding's template")
	}
}

func TestCanonicalSHADiSourceRecreationReusesOnlyItsProtectedBinding(t *testing.T) {
	r, ids, _, _, _, images := shadiFixture(t)
	ctx := context.Background()
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "declared-shadi", Namespace: r.Config.Namespace, UID: "original-source", Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "shadi"}}
	raw, _ := json.Marshal(ids)
	source.Data["identity.yaml"] = string(raw)
	if err := r.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	runtime := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		t.Fatal(err)
	}
	for key, value := range images {
		runtime.Data[key] = value
	}
	helper := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf 'did:key:%s\\n' \"$2\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	runtime.Data["SHADI_IDENTITY_BINARY"] = helper
	if err := r.Update(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	name := "ioc-shadi-" + fixture.Hash([]byte(r.Config.Installation + "|team|" + string(source.UID)))[:20]
	binding := fixture.Object(fixture.BindingGVK, "team", name)
	binding.SetUID("protected-binding")
	binding.SetLabels(map[string]string{fixture.OwnerLabel: name})
	binding.SetAnnotations(map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", fixture.CanonicalSourceAnnotation: source.Name, fixture.ShadiCredentialEpoch: "1"})
	binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "pending"}
	if err := r.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	oldGeneration, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	_ = unstructured.SetNestedMap(binding.Object, map[string]interface{}{"epoch": "installation:protected-binding", "generation": oldGeneration, "revision": int64(100), "revoked": false, "expires_at": time.Now().Add(30 * time.Second).Format(time.RFC3339Nano), "pods": map[string]interface{}{"old-pod-proof": []interface{}{"10.0.0.1"}}}, "status", "runtimeGate")
	if err := r.Status().Update(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := r.Delete(ctx, source); err != nil {
		t.Fatal(err)
	}
	source.UID = "replacement-source"
	source.ResourceVersion = ""
	if err := r.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	current, _, _ := unstructured.NestedString(binding.Object, "spec", "masUID")
	generation, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	if current != string(source.UID) || generation == oldGeneration || binding.GetAnnotations()[fixture.ShadiCredentialEpoch] != "2" {
		t.Fatal("recreated source did not rotate and restage its protected binding")
	}
	bindings, err := kube.ListBindings(ctx, r, r.Config, source.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(bindings) != 1 || bindings[0].GetName() != name {
		t.Fatal("source recreation created a competing binding")
	}
	grant, _, _ := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
	if grant["revoked"] != true {
		t.Fatal("new source inherited prior physical admission")
	}
	if pods, _ := grant["pods"].(map[string]interface{}); len(pods) != 0 {
		t.Fatal("old Pod proof survived recreation")
	}
}

func TestCanonicalSHADiBindingRejectsAmbiguousOrBorrowedOwnership(t *testing.T) {
	for _, scenario := range []string{"ambiguous", "borrowed", "provenance", "deleting"} {
		t.Run(scenario, func(t *testing.T) {
			r, _, _, _, _, _ := shadiFixture(t)
			ctx := context.Background()
			source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "declared-shadi", Namespace: r.Config.Namespace, UID: "replacement"}, Data: map[string]string{"namespace": "team"}}
			name := "ioc-shadi-" + fixture.Hash([]byte(r.Config.Installation + "|team|original"))[:20]
			binding := fixture.Object(fixture.BindingGVK, "team", name)
			binding.SetUID("protected-binding")
			binding.SetLabels(map[string]string{fixture.OwnerLabel: name})
			binding.SetAnnotations(map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", fixture.CanonicalSourceAnnotation: source.Name, fixture.ShadiCredentialEpoch: "1"})
			binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": "original", "workloadName": source.Name, "deploymentUID": "original", "profileName": source.Name, "configurationHash": "pending"}
			if scenario == "borrowed" {
				binding.SetLabels(map[string]string{fixture.OwnerLabel: "unrelated-binding"})
			}
			if scenario == "provenance" {
				_ = unstructured.SetNestedField(binding.Object, "unrelated-source", "spec", "masName")
			}
			if scenario == "deleting" {
				binding.SetFinalizers([]string{"test.example/retain"})
			}
			if err := r.Create(ctx, binding); err != nil {
				t.Fatal(err)
			}
			if scenario == "deleting" {
				if err := r.Delete(ctx, binding); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "ambiguous" {
				other := binding.DeepCopy()
				other.SetName("another-binding")
				other.SetUID("another-uid")
				other.SetResourceVersion("")
				if err := r.Create(ctx, other); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := fixture.ShadiRuntime(r).Binding(ctx, source); err == nil {
				t.Fatal("unqualified binding ownership accepted")
			}
		})
	}
}

type canonicalBeforeCreateClient struct {
	client.Client
	beforeCreate func(client.Object)
}

func (c canonicalBeforeCreateClient) Create(ctx context.Context, object client.Object, options ...client.CreateOption) error {
	if c.beforeCreate != nil {
		c.beforeCreate(object)
	}
	return c.Client.Create(ctx, object, options...)
}

func TestCanonicalSHADiNamespaceMoveRevokesBeforeCreatingReplacementBinding(t *testing.T) {
	r, c, _, source := fixture.CanonicalStageFixture(t)
	ctx := context.Background()
	old := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(old), old); err != nil {
		t.Fatal(err)
	}
	_ = unstructured.SetNestedMap(old.Object, map[string]interface{}{"revoked": false, "revision": int64(1)}, "status", "runtimeGate")
	if err := c.Status().Update(ctx, old); err != nil {
		t.Fatal(err)
	}
	runtime := &corev1.ConfigMap{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"SHADI_HOST_IMAGE", "SHADI_MCP_HOST_IMAGE", "SHADI_VERIFIER_IMAGE"} {
		runtime.Data[key] = "registry/qualified@sha256:" + strings.Repeat("a", 64)
	}
	if err := c.Update(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	r.Config.WorkloadNamespaces = append(r.Config.WorkloadNamespaces, "other")
	source.Data["namespace"] = "other"
	source.Data["adapter"] = "shadi"
	source.Data["identity.yaml"] = strings.ReplaceAll(source.Data["identity.yaml"], "kubernetes:team/", "kubernetes:other/")
	if err := c.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	created := false
	r.Client = canonicalBeforeCreateClient{Client: c, beforeCreate: func(object client.Object) {
		if object.GetObjectKind().GroupVersionKind() != fixture.BindingGVK || object.GetNamespace() != "other" {
			return
		}
		created = true
		if err := c.Get(ctx, client.ObjectKeyFromObject(old), old); err != nil {
			t.Fatal(err)
		}
		gate, _, _ := unstructured.NestedMap(old.Object, "status", "runtimeGate")
		if gate["revoked"] != true {
			t.Fatal("replacement binding created before old namespace was revoked")
		}
	}}
	fixture.CanonicalReconcile(t, r, source.Name)
	if !created {
		t.Fatal("replacement binding was not staged")
	}
}

func TestCanonicalInPlaceAdapterTransitionRetainsProtectionWithoutCompetingBinding(t *testing.T) {
	r, c, dep, source := fixture.CanonicalStageFixture(t)
	ctx := context.Background()
	source.Data["adapter"] = "shadi"
	if err := c.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(source), source); err != nil {
		t.Fatal(err)
	}
	if source.Annotations["ioc.cisco.com/reason"] != "UnsupportedAdapterTransition" {
		t.Fatalf("in-place adapter boundary not reported: %v", source.Annotations)
	}
	bindings, err := kube.ListBindings(ctx, r, r.Config, source.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(bindings) != 1 {
		t.Fatal("competing adapter binding was created")
	}
	grant, _, _ := unstructured.NestedMap(bindings[0].Object, "status", "runtimeGate")
	if grant["revoked"] != true {
		t.Fatal("old adapter admission was not suspended")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Template.Labels[fixture.OwnerLabel] != bindings[0].GetName() {
		t.Fatal("old interception ownership was removed")
	}
}

func TestCanonicalSHADiToEnvoyTransitionDoesNotCreateCompetingNativeSetup(t *testing.T) {
	r, c, dep, source := fixture.CanonicalStageFixture(t)
	ctx := context.Background()
	name := "ioc-shadi-" + fixture.Hash([]byte(r.Config.Installation + "|team|" + string(source.UID)))[:20]
	old := fixture.Object(fixture.BindingGVK, "team", name)
	old.SetUID("prior-shadi-binding")
	old.SetAnnotations(map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", fixture.CanonicalSourceAnnotation: source.Name, fixture.ShadiCredentialEpoch: "1"})
	old.SetLabels(map[string]string{fixture.OwnerLabel: name})
	old.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "prior-shadi-generation"}
	if err := c.Create(ctx, old); err != nil {
		t.Fatal(err)
	}
	dep.Spec.Template.Labels[fixture.OwnerLabel] = name
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	before, err := kube.ListBindings(ctx, r, r.Config, source.Name)
	if err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	after, err := kube.ListBindings(ctx, r, r.Config, source.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatal("competing native binding was created")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(source), source); err != nil {
		t.Fatal(err)
	}
	if source.Annotations["ioc.cisco.com/reason"] != "UnsupportedAdapterTransition" {
		t.Fatal("SHADi to Envoy boundary was not explicit")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(old), old); err != nil {
		t.Fatal(err)
	}
	gate, _, _ := unstructured.NestedMap(old.Object, "status", "runtimeGate")
	if gate["revoked"] != true {
		t.Fatal("old SHADi gate retained admission")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Template.Labels[fixture.OwnerLabel] != name {
		t.Fatal("trusted-host ownership was stripped")
	}
}

func shadiFixture(t *testing.T) (*fixture.Reconciler, reconciler.IdentityConfig, reconciler.HTTPPlan, reconciler.SHADiOptions, map[string]*appsv1.Deployment, map[string]string) {
	runtime, ids, plan, opts, deps, images := optest.SHADiFixture(t)
	return &fixture.Reconciler{Client: runtime.Client, Config: runtime.Config}, ids, plan, opts, deps, images
}

func TestSHADiConditionsRecoverWithFreshGrantAndResetOnRevocation(t *testing.T) {
	r, _, _, _ := fixture.Fixture(t)
	ctx := context.Background()
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "shadi-identities", Namespace: r.Config.Namespace, UID: "source-uid"}}
	if err := r.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	binding := fixture.Object(fixture.BindingGVK, "team", "shadi-binding")
	binding.SetUID("binding-uid")
	binding.Object["spec"] = map[string]interface{}{"configurationHash": "generation"}
	if err := r.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := (&statusreport.Reporter{Client: r, Recorder: r.Recorder}).Conditions(ctx, binding, map[string]bool{"Qualified": false, "ProxyReady": false, "ProfileResolved": false, "DeploymentPatched": false, "AuditCFNReachable": false}, "SHADiPhysicalCredentialInstallationFailed"); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []struct {
		phase     string
		revoked   bool
		qualified bool
	}{{"Prepared", true, false}, {"Active", false, true}, {"Prepared", true, false}} {
		current := &corev1.ConfigMap{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(source), current); err != nil {
			t.Fatal(err)
		}
		writer := &activation.Writer{Client: r, Config: r.Config, Observation: &activation.Observation{Source: current.DeepCopy(), ObservedAt: time.Now()}}
		pods := map[string][]string(nil)
		if !stage.revoked {
			pods = map[string][]string{"pod-uid": {"10.0.0.1"}}
		}
		if err := writer.SHADi(ctx, current, binding, pods, stage.revoked, stage.phase); err != nil {
			t.Fatal(err)
		}
		actual := fixture.Object(fixture.BindingGVK, "team", "shadi-binding")
		if err := r.Get(ctx, client.ObjectKeyFromObject(binding), actual); err != nil {
			t.Fatal(err)
		}
		want := "False"
		if stage.qualified {
			want = "True"
		}
		if fixture.Condition(actual, "Qualified") != want || fixture.Condition(actual, "ProxyReady") != want {
			t.Fatalf("%s qualification conditions stale: %v", stage.phase, actual.Object["status"])
		}
		if fixture.Condition(actual, "ProfileResolved") != "True" || fixture.Condition(actual, "DeploymentPatched") != "True" {
			t.Fatalf("prepared physical configuration kept stale failure: %v", actual.Object["status"])
		}
		if fixture.Condition(actual, "AuditCFNReachable") == "True" {
			t.Fatal("unprobed CFN reported reachable")
		}
		if fixture.Condition(actual, "AuditCFNReachable") != "Unknown" {
			t.Fatalf("%s kept stale audit reachability: %v", stage.phase, actual.Object["status"])
		}
		conditions, _, _ := unstructured.NestedSlice(actual.Object, "status", "conditions")
		for _, raw := range conditions {
			condition := raw.(map[string]interface{})
			if condition["type"] == "AuditCFNReachable" && condition["reason"] != "SHADiAuditReachabilityNotObserved" {
				t.Fatalf("%s kept stale audit failure diagnostics: %v", stage.phase, condition)
			}
		}
		revoked, _, _ := unstructured.NestedBool(actual.Object, "status", "runtimeGate", "revoked")
		if revoked != stage.revoked {
			t.Fatal("condition sync changed admission safety")
		}
	}
}

type custodyDeleteClient struct {
	client.Client
	t         *testing.T
	binding   types.NamespacedName
	deletions int
}

func (c *custodyDeleteClient) Delete(ctx context.Context, object client.Object, options ...client.DeleteOption) error {
	b := fixture.Object(fixture.BindingGVK, c.binding.Namespace, c.binding.Name)
	if err := c.Get(ctx, c.binding, b); err != nil {
		c.t.Fatal(err)
	}
	revoked, _, _ := unstructured.NestedBool(b.Object, "status", "runtimeGate", "revoked")
	if !revoked || b.GetAnnotations()[fixture.ShadiCredentialEpoch] != "2" {
		c.t.Fatal("host credentials deleted before admission revocation and durable identity rotation")
	}
	c.deletions++
	return c.Client.Delete(ctx, object, options...)
}

func TestSHADiHostCustodyCleanupRevokesRotatesAndPreservesUnrelatedSecrets(t *testing.T) {
	r, c, _, _ := fixture.Fixture(t)
	ctx := context.Background()
	generation := fixture.Hash([]byte("prior-generation"))
	name := "binding"
	b := fixture.Object(fixture.BindingGVK, "team", name)
	b.SetUID("binding-uid")
	b.SetAnnotations(map[string]string{fixture.ShadiCredentialEpoch: "1"})
	b.Object["spec"] = map[string]interface{}{"configurationHash": generation}
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	directory := fixture.ShadiDirectoryName(name, generation, "planner-host")
	meta := metav1.ObjectMeta{Name: directory, Namespace: "team", Labels: map[string]string{fixture.OwnerLabel: name}, Annotations: map[string]string{fixture.HashAnnotation: generation}}
	exposed := &corev1.Secret{ObjectMeta: meta, Immutable: fixture.BoolPointer(true), Data: map[string][]byte{"seed": []byte("unit-test-seed"), "did": []byte("unit-test-did"), "members": []byte("unit-test-members")}}
	public := &corev1.ConfigMap{ObjectMeta: meta, Immutable: fixture.BoolPointer(true), Data: map[string]string{"host.json": "{}"}}
	for _, object := range []client.Object{exposed, public} {
		if err := c.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	unrelated := exposed.DeepCopy()
	unrelated.Name = "application-data"
	unrelated.ResourceVersion = ""
	unowned := exposed.DeepCopy()
	unowned.Name = fixture.ShadiDirectoryName("different-binding", generation, "host")
	unowned.Labels = map[string]string{fixture.OwnerLabel: "different-binding"}
	unowned.ResourceVersion = ""
	verifier := exposed.DeepCopy()
	verifier.Name = fixture.ShadiDirectoryName(name, generation, "verifier")
	verifier.Data = map[string][]byte{"ca.crt": []byte("unit-test-public-ca"), "client.key": []byte("unit-test-verifier-key")}
	verifier.ResourceVersion = ""
	protected := exposed.DeepCopy()
	protected.Namespace = r.Config.Namespace
	protected.Name = "protected-material"
	protected.ResourceVersion = ""
	for _, object := range []client.Object{unrelated, unowned, verifier, protected} {
		if err := c.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	checking := &custodyDeleteClient{Client: c, t: t, binding: types.NamespacedName{Namespace: "team", Name: name}}
	r.Client = checking
	removed, err := fixture.ShadiRuntime(r).RetirePublishedHosts(ctx, b)
	if err != nil || !removed || checking.deletions != 2 {
		t.Fatalf("retirement incomplete: removed=%v deletes=%d err=%v", removed, checking.deletions, err)
	}
	if err = c.Get(ctx, client.ObjectKeyFromObject(exposed), &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Fatal("exposed host credential remains in workload namespace")
	}
	for _, object := range []*corev1.Secret{unrelated, unowned, verifier, protected} {
		if err = c.Get(ctx, client.ObjectKeyFromObject(object), &corev1.Secret{}); err != nil {
			t.Fatal("unrelated/protected secret removed", err)
		}
	}
	removed, err = fixture.ShadiRuntime(r).RetirePublishedHosts(ctx, b)
	if err != nil || removed || b.GetAnnotations()[fixture.ShadiCredentialEpoch] != "2" {
		t.Fatal("stable cleanup rotated credentials again")
	}
}

func TestSHADiHostDirectoryCanNeverBePublishedAsNamespaceSecret(t *testing.T) {
	r, c, _, _ := fixture.Fixture(t)
	files := map[string][]byte{"hosts/host/host.json": []byte("{}"), "hosts/host/seed": []byte("unit-test-only")}
	if err := fixture.ShadiRuntime(r).PublishDirectory(context.Background(), "team", "binding", fixture.Hash([]byte("generation")), "host", "hosts/host/", files); err == nil {
		t.Fatal("trusted host material exposed through a workload-namespace Secret")
	}
	secrets := &corev1.SecretList{}
	if err := c.List(context.Background(), secrets, client.InNamespace("team")); err != nil || len(secrets.Items) != 0 {
		t.Fatal("host publication had side effects")
	}
}

func TestSHADiHostCustodyCleanupOnRemovedOrInvalidIdentitySource(t *testing.T) {
	for _, action := range []string{"removed", "invalid"} {
		t.Run(action, func(t *testing.T) {
			r, c, _, _ := fixture.Fixture(t)
			r.Config.WorkloadNamespaces = []string{"team"}
			r.Config.Installation = "installation"
			ctx := context.Background()
			generation := fixture.Hash([]byte("obsolete-host-generation"))
			binding := fixture.Object(fixture.BindingGVK, "team", "binding")
			binding.SetUID("binding-uid")
			binding.SetAnnotations(map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", fixture.CanonicalSourceAnnotation: "source", fixture.ShadiCredentialEpoch: "1"})
			binding.Object["spec"] = map[string]interface{}{"configurationHash": generation, "workloadName": "removed-workload"}
			if err := c.Create(ctx, binding); err != nil {
				t.Fatal(err)
			}
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: fixture.ShadiDirectoryName(binding.GetName(), generation, "host"), Namespace: "team", Labels: map[string]string{fixture.OwnerLabel: binding.GetName()}, Annotations: map[string]string{fixture.HashAnnotation: generation}}, Immutable: fixture.BoolPointer(true), Data: map[string][]byte{"seed": []byte("unit-test-seed"), "did": []byte("unit-test-did"), "members": []byte("unit-test-members")}}
			if err := c.Create(ctx, secret); err != nil {
				t.Fatal(err)
			}
			unrelated := secret.DeepCopy()
			unrelated.Name = "application-secret"
			unrelated.ResourceVersion = ""
			if err := c.Create(ctx, unrelated); err != nil {
				t.Fatal(err)
			}
			var err error
			if action == "removed" {
				_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: fixture.IdentityRequestPrefix + "source"}})
			} else {
				source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: r.Config.Namespace, Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "identity.yaml": "invalid: ["}}
				if createErr := c.Create(ctx, source); createErr != nil {
					t.Fatal(createErr)
				}
				_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: fixture.IdentityRequestPrefix + "source"}})
				if getErr := c.Get(ctx, client.ObjectKeyFromObject(source), source); getErr != nil {
					t.Fatal(getErr)
				}
				if source.Annotations["ioc.cisco.com/reason"] != "InvalidIdentityConfiguration" {
					t.Fatal("invalid source was not suspended")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = c.Get(ctx, client.ObjectKeyFromObject(secret), &corev1.Secret{}); !apierrors.IsNotFound(err) {
				t.Fatal("retired or invalid identity retained published host credentials", err)
			}
			if err = c.Get(ctx, client.ObjectKeyFromObject(unrelated), &corev1.Secret{}); err != nil {
				t.Fatal("cleanup removed unrelated application secret", err)
			}
			if err = c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			revoked, _, _ := unstructured.NestedBool(binding.Object, "status", "runtimeGate", "revoked")
			if !revoked || binding.GetAnnotations()[fixture.ShadiCredentialEpoch] != "2" {
				t.Fatal("retired source did not revoke and rotate the exposed identity generation")
			}
		})
	}
}
