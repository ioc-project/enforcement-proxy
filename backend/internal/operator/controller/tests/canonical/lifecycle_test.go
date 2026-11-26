// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
	watches "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/watches"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	envoydiscovery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	install "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/install"
	qualification "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func TestCanonicalTopologyUsesDeclaredIDsAndPreservesAddresses(t *testing.T) {
	r, c, source, _ := fixture.Fixture(t)
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	source.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "A2A_HTTP_URLS", Value: `{"peer":"http://peer.team.svc.cluster.local:8000"}`}}
	source.Spec.Template.Spec.ServiceAccountName = "source"
	if err := c.Update(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	target := source.DeepCopy()
	target.Name = "peer"
	target.UID = "peer-uid"
	target.ResourceVersion = ""
	target.Spec.Selector.MatchLabels = map[string]string{"app": "peer"}
	target.Spec.Template.Labels = map[string]string{"app": "peer"}
	target.Spec.Template.Spec.Containers[0].Env = nil
	target.Spec.Template.Spec.ServiceAccountName = "peer"
	if err := c.Create(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "peer"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "peer"}, Ports: []corev1.ServicePort{{Port: 8000}}}}
	if err := c.Create(context.Background(), service); err != nil {
		t.Fatal(err)
	}
	ids := reconciler.IdentityConfig{MASID: "canonical-mas", Workloads: []reconciler.WorkloadIdentity{{Reference: "kubernetes:team/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "canonical-src"}, {Reference: "kubernetes:team/Deployment:peer", Kind: reconciler.AgentResource, AgentID: "canonical-peer"}}}
	profiles, _, _, err := (&envoydiscovery.Discovery{Reader: r, Config: r.Config}).BuildTopology(context.Background(), "team", ids)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(profiles["agent"], "canonical-mas") || !strings.Contains(profiles["agent"], "canonical-peer") || !strings.Contains(profiles["agent"], "outbound|8000||peer.team.svc.cluster.local") {
		t.Fatalf("wrong generated profile: %s", profiles["agent"])
	}
	if strings.Contains(profiles["agent"], "http://") {
		t.Fatal("endpoint rewritten into route identity")
	}
}

func TestCanonicalConfigReconcileStagesGeneratedProfileAndIDs(t *testing.T) {
	r, c, source, _ := fixture.Fixture(t)
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	_ = discoveryv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	source.Spec.Template.Spec.ServiceAccountName = "source"
	source.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "OPENAI_BASE_URL", Value: "http://provider:8000/v1"}}
	if err := c.Update(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "operator", Name: "identity-one", UID: "config-uid", Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "envoy", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-src\nexternal_destinations:\n- setting: OPENAI_BASE_URL\n  agent_id: canonical-provider\n"}}
	if err := c.Create(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "operator", Name: fixture.IdentityRequestPrefix + cm.Name}}); err != nil {
		t.Fatal(err)
	}
	got := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(source), got); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got.Spec.Template.Spec.Containers[0].Env)
	if !strings.Contains(string(raw), "canonical-src") || !strings.Contains(string(raw), "canonical-mas") {
		t.Fatalf("canonical IDs not propagated: %s", raw)
	}
	if !strings.Contains(string(raw), "http://provider:8000/v1") {
		t.Fatal("transparent address changed")
	}
	profile := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: fixture.BindingName(cm.Name, "agent") + "-profile"}, profile); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(profile.Data["sidecar-spec.yaml"], "canonical-provider") {
		t.Fatal("generated routes absent")
	}
}

func TestCanonicalStableObservationDoesNotRolloutAndIDChangeFences(t *testing.T) {
	r, c, dep, cm := fixture.CanonicalStageFixture(t)
	before, _ := json.Marshal(dep.Spec)
	fixture.CanonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep)
	after, _ := json.Marshal(dep.Spec)
	if string(before) != string(after) {
		t.Fatal("stable identity caused a rollout")
	}
	binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(cm.Name, "agent"))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	oldHash, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	cm.Data["identity.yaml"] = strings.Replace(cm.Data["identity.yaml"], "canonical-src", "replacement-src", 1)
	if err := c.Update(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding)
	newHash, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	if newHash == oldHash {
		t.Fatal("logical ID change kept old generation")
	}
	raw, _, _ := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
	if raw["revoked"] != true {
		t.Fatal("unqualified replacement generation admitted")
	}
}

func TestCanonicalAutomaticallyQualifiesEachActualPodWithoutAuditAndRetires(t *testing.T) {
	r, c, dep, cm := fixture.CanonicalStageFixture(t)
	r.Probe = fixture.NativeOnlyProbe{}
	binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(cm.Name, "agent"))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	binding.SetUID("binding-uid")
	if err := c.Update(context.Background(), binding); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep)
	controller := true
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: dep.Namespace, UID: "rs-uid", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: dep.UID, Controller: &controller}}}}
	if err := c.Create(context.Background(), rs); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "actual", Namespace: dep.Namespace, UID: "pod-uid", Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: *dep.Spec.Template.Spec.DeepCopy(), Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.2"}}, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "istio-proxy", SecurityContext: fixture.QualifiedProxyTestSecurityContext(), Image: r.Config.Release.ProxyImage, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "ioc-profile", MountPath: "/etc/sidecar/profile", ReadOnly: true}, {Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins", ReadOnly: true}, {Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}}})
	fixture.SignGuardReceipt(t, pod)
	if err := c.Create(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding)
	grant, _, _ := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
	pods, _ := grant["pods"].(map[string]interface{})
	if len(pods) != 1 || pods["pod-uid"] == nil || grant["revoked"] != false {
		t.Fatalf("actual qualified Pod did not get its own lease: %+v", grant)
	}
	// An unrelated invalid deployment input must not revoke an active MAS.
	other := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "other-invalid", Namespace: r.Config.Namespace, Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "unrelated", "identity.yaml": "[invalid"}}
	if err := c.Create(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, cm.Name)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	grant, _, _ = unstructured.NestedMap(binding.Object, "status", "runtimeGate")
	if grant["revoked"] != false {
		t.Fatal("unrelated invalid configuration revoked active binding", grant)
	}
	if err := c.Delete(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding)
	grant, _, _ = unstructured.NestedMap(binding.Object, "status", "runtimeGate")
	phase, _, _ := unstructured.NestedString(binding.Object, "status", "phase")
	if grant["revoked"] != true || phase != "Retired" {
		t.Fatal("removed configuration did not retire activation")
	}
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep)
	if dep.Spec.Template.Labels[fixture.OwnerLabel] == "" {
		t.Fatal("retirement removed interception from a running workload")
	}
}

func TestDeletingCanonicalWorkloadIsNotHealthyInventory(t *testing.T) {
	r, c, dep, _ := fixture.Fixture(t)
	dep.Finalizers = []string{"test.cisco.com/hold-deletion"}
	dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "OPENAI_BASE_URL", Value: "http://provider:8000/v1"}}
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if dep.DeletionTimestamp == nil {
		t.Fatal("fixture did not retain the terminating owner")
	}
	ids := reconciler.IdentityConfig{Workspace: "default", MASID: "owner-mas", Workloads: []reconciler.WorkloadIdentity{{Reference: "kubernetes:team/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "owner-agent"}}, ExternalDestinations: []reconciler.ExternalIdentity{{Setting: "OPENAI_BASE_URL", AgentID: "owner-provider"}}}
	if profiles, _, _, err := (&envoydiscovery.Discovery{Reader: r, Config: r.Config}).BuildTopology(context.Background(), "team", ids); err == nil || profiles != nil {
		t.Fatal("terminating source owner remained eligible for a renewed generation")
	}
}

func TestCanonicalInvalidPrerequisitesNeverPatchWorkload(t *testing.T) {
	for _, kind := range []string{"abi", "plaintext", "immutable image"} {
		t.Run(kind, func(t *testing.T) {
			r, c, dep, source := fixture.CanonicalInputFixture(t)
			before := dep.Spec.DeepCopy()
			switch kind {
			case "abi":
				r.Config.Release.ABIQualified = false
			case "plaintext":
				r.Config.AllowInsecureDevelopment = false
			case "immutable image":
				r.Config.Release.ProxyImage = "registry/proxy:mutable"
			}
			fixture.CanonicalReconcile(t, r, source.Name)
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, &dep.Spec) {
				t.Fatal("invalid prerequisites patched workload")
			}
			binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			if fixture.Condition(binding, "Qualified") != "False" {
				t.Fatal("invalid prerequisites did not fail closed")
			}
		})
	}
}

func TestCanonicalRevokesRewrittenAdmittedPodAndRestoresFreshLease(t *testing.T) {
	r, c, dep, pod, source := fixture.CanonicalPodFixture(t)
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	gate := func() map[string]interface{} {
		t.Helper()
		if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		value, _, err := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if gate()["revoked"] != false {
		t.Fatal("qualified actual Pod was not admitted")
	}
	before := dep.Spec.DeepCopy()
	pristine := pod.DeepCopy()
	for i := range pod.Spec.Volumes {
		if pod.Spec.Volumes[i].Name == "ioc-pod" {
			pod.Spec.Volumes[i].DownwardAPI.Items[1].FieldRef.FieldPath = "metadata.name"
		}
	}
	if err := c.Update(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if value := gate(); value["revoked"] != true {
		t.Fatalf("admission rewrite retained lease: %+v", value)
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(pod), pod); err != nil {
		t.Fatal(err)
	}
	pod.Spec = pristine.Spec
	if err := c.Update(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if gate()["revoked"] != false {
		t.Fatal("requalified current Pod did not regain lease")
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &dep.Spec) {
		t.Fatal("lease revocation rolled the workload")
	}
}

func TestFirstInjectionContainsRuntimeWithoutWaitingForIstiodCache(t *testing.T) {
	r, c, dep, source := fixture.CanonicalInputFixture(t)
	dep.Spec.Template.Annotations["proxy.istio.io/config"] = `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}`
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	got := &appsv1.Deployment{}
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	var cfg struct {
		Concurrency int               `json:"concurrency"`
		Metadata    map[string]string `json:"proxyMetadata"`
		Stats       struct {
			InclusionRegexps []string `json:"inclusionRegexps"`
		} `json:"proxyStatsMatcher"`
	}
	if err := json.Unmarshal([]byte(got.Spec.Template.Annotations["proxy.istio.io/config"]), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Metadata["CF_ENFORCEMENT_ADDRESS"] != "cf:50051" || cfg.Metadata["BOUNDARY_ACTIVITY_ENABLED"] != "true" || cfg.Metadata["FOREIGN"] != "keep" || cfg.Concurrency != 2 {
		t.Fatalf("injection runtime missing or foreign config lost: %+v", cfg)
	}
	if !fixture.Contains(cfg.Stats.InclusionRegexps, `.*ioc\.audit_cfn.*`) {
		t.Fatal("Istio default stats matcher hides CFN audit observation metrics")
	}
	if err := envoyadapter.RemoveTemplate(got, fixture.BindingName(source.Name, "agent")); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations["proxy.istio.io/config"] != `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}` {
		t.Fatal("de-adoption did not restore the original proxy config")
	}
}

func TestAPIDefaultsDoNotBreakReconciliationOrCleanup(t *testing.T) {
	_, c, dep, source := fixture.CanonicalStageFixture(t)
	got := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	for i := range got.Spec.Template.Spec.InitContainers {
		got.Spec.Template.Spec.InitContainers[i].TerminationMessagePath = corev1.TerminationMessagePathDefault
		got.Spec.Template.Spec.InitContainers[i].TerminationMessagePolicy = corev1.TerminationMessageReadFile
	}
	mode := int32(0644)
	for i := range got.Spec.Template.Spec.Volumes {
		if v := got.Spec.Template.Spec.Volumes[i].ConfigMap; v != nil {
			v.DefaultMode = &mode
		}
		if v := got.Spec.Template.Spec.Volumes[i].DownwardAPI; v != nil {
			v.DefaultMode = &mode
		}
		if v := got.Spec.Template.Spec.Volumes[i].Secret; v != nil {
			v.DefaultMode = &mode
		}
	}
	if err := c.Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	if err := fixture.PatchTemplate(got, fixture.BindingName(source.Name, "agent"), "new-hash", fixture.BindingName(source.Name, "agent")+"-profile", fixture.ReleaseBundle(), fixture.RuntimeValues()); err != nil {
		t.Fatalf("API defaults broke update: %v", err)
	}
	if err := envoyadapter.RemoveTemplate(got, fixture.BindingName(source.Name, "agent")); err != nil {
		t.Fatalf("API defaults broke cleanup: %v", err)
	}
}

func TestReconcileRestoresOwnedProfileAfterDataIsRemoved(t *testing.T) {
	r, c, _, source := fixture.CanonicalStageFixture(t)
	cm := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: "team", Name: fixture.BindingName(source.Name, "agent") + "-profile"}
	if err := c.Get(context.Background(), key, cm); err != nil {
		t.Fatal(err)
	}
	cm.Data = nil
	if err := c.Update(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(context.Background(), key, cm); err != nil {
		t.Fatal(err)
	}
	if cm.Data["sidecar-spec.yaml"] == "" || !strings.Contains(cm.Data["sidecar-spec.yaml"], "canonical-provider") {
		t.Fatal("owned profile was not restored")
	}
}

func TestQualificationRequiresDesiredReplicaAndPodCounts(t *testing.T) {
	one, three, zero := int32(1), int32(3), int32(0)
	for _, tt := range []struct {
		name     string
		desired  *int32
		replicas int32
		pods     int
		observed int64
		want     bool
	}{
		{name: "partial scale up", desired: &three, replicas: 1, pods: 1, observed: 2},
		{name: "missing pods", desired: &three, replicas: 3, pods: 1, observed: 2},
		{name: "unobserved generation", desired: &one, replicas: 1, pods: 1, observed: 1},
		{name: "default one", replicas: 1, pods: 1, observed: 2, want: true},
		{name: "complete three", desired: &three, replicas: 3, pods: 3, observed: 2, want: true},
		{name: "scaled to zero", desired: &zero, observed: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c, dep, _ := fixture.Fixture(t)
			r.Probe = fixture.QualificationProbe{}
			if err := c.Create(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "binding-profile"}}); err != nil {
				t.Fatal(err)
			}
			dep.Generation = 2
			dep.Spec.Replicas = tt.desired
			dep.Status = appsv1.DeploymentStatus{ObservedGeneration: tt.observed, Replicas: tt.replicas, UpdatedReplicas: tt.replicas, ReadyReplicas: tt.replicas}
			for i := 0; i < tt.pods; i++ {
				pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: types.UID(fmt.Sprintf("pod-%d", i)), Namespace: "team", Name: fmt.Sprintf("agent-%d", i), Labels: map[string]string{fixture.OwnerLabel: "binding"}, Annotations: map[string]string{fixture.HashAnnotation: "hash"}}, Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
				init, volume, guardErr := nodeguard.Startup(r.Config.Release.NodeGuardImage, r.Config.Release.NodeGuardPublicKey, "envoy")
				if guardErr != nil {
					t.Fatal(guardErr)
				}
				pod.Spec.InitContainers = []corev1.Container{init}
				pod.Spec.Volumes = []corev1.Volume{volume}
				fixture.SignGuardReceipt(t, pod)
				if err := c.Create(context.Background(), pod); err != nil {
					t.Fatal(err)
				}
			}
			ready, auditCFN, err := (&qualification.Runtime{Reader: r, Config: r.Config, Probe: r.Probe}).Qualify(context.Background(), dep, "binding", "hash")
			if err != nil || (ready && auditCFN) != tt.want {
				t.Fatalf("qualification = %v, %v, %v; want %v", ready, auditCFN, err, tt.want)
			}
		})
	}
}

func TestSelectedReleaseBundleUpdatesAndInvalidBundleFailsClosed(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := fixture.CanonicalInputFixture(t)
	r.Config.ReleaseBundleConfigMap = "selected-release"
	bundle := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "selected-release", Namespace: "operator"}}
	setBundle := func(value fixture.Release) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		bundle.Data = map[string]string{"bundle.json": string(raw)}
	}
	setBundle(fixture.ReleaseBundle())
	if err := c.Create(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	got := &appsv1.Deployment{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	originalHash := got.Spec.Template.Annotations[fixture.HashAnnotation]
	next := fixture.ReleaseBundle()
	next.ID = "next-release"
	next.ProxyImage = "registry/proxy@sha256:" + strings.Repeat("c", 64)
	setBundle(next)
	if err := c.Update(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations[fixture.HashAnnotation] == originalHash || got.Spec.Template.Annotations["sidecar.istio.io/proxyImage"] != next.ProxyImage {
		t.Fatal("same-named release update did not roll workload to the selected bundle")
	}
	if r.Config.Release.ID != "test-release" {
		t.Fatal("reconciliation mutated shared release configuration")
	}
	before := got.Spec.DeepCopy()
	bundle.Data["bundle.json"] = `{"abiQualified": false}`
	if err := c.Update(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	b := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &got.Spec) || fixture.Condition(b, "Qualified") != "False" || fixture.Condition(b, "ProfileResolved") != "False" {
		t.Fatal("invalid selected bundle did not fail closed")
	}
}

func TestUpsertProjectsLocalBindingData(t *testing.T) {
	r, c, _, _ := fixture.Fixture(t)
	ctx := context.Background()
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "binding-profile", Namespace: "team", Labels: map[string]string{fixture.OwnerLabel: "binding"}}, Data: map[string]string{"sidecar-spec.yaml": "unchanged", "local-workload.json": "empty"}}
	if err := (&install.Store{Client: r}).Upsert(ctx, cm, "binding"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"approved", "revoked"} {
		cm.Data["local-workload.json"] = value
		if err := (&install.Store{Client: r}).Upsert(ctx, cm, "binding"); err != nil {
			t.Fatal(err)
		}
		got := &corev1.ConfigMap{}
		if err := c.Get(ctx, client.ObjectKeyFromObject(cm), got); err != nil {
			t.Fatal(err)
		}
		if got.Data["local-workload.json"] != value {
			t.Fatal("approval change was not projected")
		}
	}
}

func TestAdmittedLocalArtifactsRejectAdmissionRewrites(t *testing.T) {
	r, c, dep, pod, _ := fixture.CanonicalPodFixture(t)
	ctx := context.Background()
	if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: "agent"}, dep); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: pod.Name}, pod); err != nil {
		t.Fatal(err)
	}
	if err := fixture.ValidateAdmittedLocalArtifacts(*pod, dep, r.Config.Release); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*corev1.Pod){
		"identity field": func(p *corev1.Pod) {
			for i := range p.Spec.Volumes {
				if p.Spec.Volumes[i].Name == "ioc-pod" {
					p.Spec.Volumes[i].DownwardAPI.Items[1].FieldRef.FieldPath = "metadata.name"
				}
			}
		},
		"identity file path": func(p *corev1.Pod) {
			for i := range p.Spec.Volumes {
				if p.Spec.Volumes[i].Name == "ioc-pod" {
					p.Spec.Volumes[i].DownwardAPI.Items[1].Path = "asserted-uid"
				}
			}
		},
		"profile source": func(p *corev1.Pod) {
			for i := range p.Spec.Volumes {
				if p.Spec.Volumes[i].Name == "ioc-profile" {
					p.Spec.Volumes[i].ConfigMap.Name = "foreign"
				}
			}
		},
		"proxy mount writable":     func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts[0].ReadOnly = false },
		"proxy mount moved":        func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts[0].MountPath = "/asserted" },
		"proxy subpath":            func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts[0].SubPath = "uid" },
		"proxy subpath expression": func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts[0].SubPathExpr = "$(UID)" },
		"proxy missing mount":      func(p *corev1.Pod) { p.Spec.Containers[1].VolumeMounts = p.Spec.Containers[1].VolumeMounts[1:] },
		"shadow directory": func(p *corev1.Pod) {
			p.Spec.Containers[1].VolumeMounts = append(p.Spec.Containers[1].VolumeMounts, corev1.VolumeMount{Name: "other", MountPath: "/etc/sidecar"})
		},
		"shadow file": func(p *corev1.Pod) {
			p.Spec.Containers[1].VolumeMounts = append(p.Spec.Containers[1].VolumeMounts, corev1.VolumeMount{Name: "other", MountPath: "/etc/sidecar/pod/uid"})
		},
		"proxy image":     func(p *corev1.Pod) { p.Spec.Containers[1].Image = "foreign" },
		"installer image": func(p *corev1.Pod) { p.Spec.InitContainers[0].Image = "foreign" },
		"installer restartable": func(p *corev1.Pod) {
			v := corev1.ContainerRestartPolicyAlways
			p.Spec.InitContainers[0].RestartPolicy = &v
		},
		"installer lifecycle": func(p *corev1.Pod) {
			p.Spec.InitContainers[0].Lifecycle = &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: []string{"sh", "-c", "other"}}}}
		},
		"installer readiness": func(p *corev1.Pod) {
			p.Spec.InitContainers[0].ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"other"}}}}
		},
		"installer liveness": func(p *corev1.Pod) {
			p.Spec.InitContainers[0].LivenessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"other"}}}}
		},
		"installer startup": func(p *corev1.Pod) {
			p.Spec.InitContainers[0].StartupProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"other"}}}}
		},
		"installer command":     func(p *corev1.Pod) { p.Spec.InitContainers[0].Command = []string{"other"} },
		"installer args":        func(p *corev1.Pod) { p.Spec.InitContainers[0].Args = []string{"other"} },
		"installer environment": func(p *corev1.Pod) { p.Spec.InitContainers[0].Env = []corev1.EnvVar{{Name: "OTHER", Value: "x"}} },
		"installer mount":       func(p *corev1.Pod) { p.Spec.InitContainers[0].VolumeMounts[0].SubPath = "other" },
		"installer missing":     func(p *corev1.Pod) { p.Spec.InitContainers = p.Spec.InitContainers[1:] },
		"installer privilege": func(p *corev1.Pod) {
			enabled := true
			p.Spec.InitContainers[0].SecurityContext = &corev1.SecurityContext{Privileged: &enabled}
		},
		"CNI bypass": func(p *corev1.Pod) {
			p.Spec.InitContainers = append(p.Spec.InitContainers, corev1.Container{Name: "istio-init"})
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			changed := pod.DeepCopy()
			mutate(changed)
			if err := fixture.ValidateAdmittedLocalArtifacts(*changed, dep, r.Config.Release); err == nil {
				t.Fatal("admission rewrite accepted")
			}
		})
	}
	// Kubernetes' default service-account mount is expected admission behavior.
	admitted := pod.DeepCopy()
	admitted.Spec.InitContainers[1].VolumeMounts = append(admitted.Spec.InitContainers[1].VolumeMounts, corev1.VolumeMount{Name: "kube-api-access-default", MountPath: "/var/run/secrets/kubernetes.io/serviceaccount", ReadOnly: true})
	if err := fixture.ValidateAdmittedLocalArtifacts(*admitted, dep, r.Config.Release); err != nil {
		t.Fatal(err)
	}
}

// This regression catches discarded validation context and accidental disclosure
// of user-controlled values through binding conditions or warning events.
func TestReconcileReportsSafeValidationDiagnostics(t *testing.T) {
	const privateValue = "private-customer-token"
	for _, tt := range []struct {
		name, bundle, reason, diagnostic string
		configure                        func(*fixture.Config)
	}{
		{name: "bundle syntax", bundle: `{"` + privateValue + `":`, reason: "InvalidRelease", diagnostic: "valid JSON"},
		{name: "bundle unknown field", bundle: `{"` + privateValue + `":true}`, reason: "InvalidRelease", diagnostic: "unknown field"},
		{name: "bundle field type", bundle: `{"proxyImage":{"` + privateValue + `":true}}`, reason: "InvalidRelease", diagnostic: "proxyImage"},
		{name: "bundle trailing object", bundle: `{} {"` + privateValue + `":true}`, reason: "InvalidRelease", diagnostic: "one JSON object"},
		{name: "bundle qualification", bundle: `{"abiQualified":false}`, reason: "InvalidRelease", diagnostic: "ABI qualification"},
		{name: "release artifacts", configure: func(c *fixture.Config) { c.Release.ProxyImage = privateValue }, reason: "InvalidRelease", diagnostic: "immutable sha256 digests"},
		{name: "release checksum", configure: func(c *fixture.Config) { c.Release.WasmSHA256 = privateValue }, reason: "InvalidRelease", diagnostic: "Wasm file checksum"},
		{name: "operator config", configure: func(c *fixture.Config) { c.TelemetryProvider = "" }, reason: "InvalidRelease", diagnostic: "telemetry provider"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c, dep, source := fixture.CanonicalInputFixture(t)
			events := record.NewFakeRecorder(10)
			r.Recorder = events
			if tt.configure != nil {
				tt.configure(&r.Config)
			}
			if tt.bundle != "" {
				r.Config.ReleaseBundleConfigMap = "selected-release"
				if err := c.Create(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "selected-release", Namespace: "operator"}, Data: map[string]string{"bundle.json": tt.bundle}}); err != nil {
					t.Fatal(err)
				}
			}
			fixture.CanonicalReconcile(t, r, source.Name)
			binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
				t.Fatal(err)
			}
			conditions, _, _ := unstructured.NestedSlice(binding.Object, "status", "conditions")
			if len(conditions) != 5 {
				t.Fatalf("got %d conditions; want all five qualification conditions", len(conditions))
			}
			for _, item := range conditions {
				condition := item.(map[string]interface{})
				message, _ := condition["message"].(string)
				if condition["status"] != "False" || condition["reason"] != tt.reason || !strings.Contains(message, tt.diagnostic) {
					t.Errorf("missing diagnostic %q with stable reason %s: %+v", tt.diagnostic, tt.reason, condition)
				}
				if strings.Contains(message, privateValue) {
					t.Error("condition disclosed private input")
				}
			}
			select {
			case event := <-events.Events:
				if !strings.Contains(event, tt.reason) || !strings.Contains(event, tt.diagnostic) || strings.Contains(event, privateValue) {
					t.Errorf("unsafe or unhelpful event: %s", event)
				}
			default:
				t.Error("missing validation warning event")
			}
			got := &appsv1.Deployment{}
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Spec, dep.Spec) {
				t.Error("invalid prerequisites patched workload")
			}
		})
	}
}

func TestProductionRetirementReleasesOnlyOwnFinalizerAfterWorkloadGone(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := fixture.CanonicalStageFixture(t)
	binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	binding.SetFinalizers(append(binding.GetFinalizers(), "foreign.example/keep"))
	if err := c.Update(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, source); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if !fixture.Contains(binding.GetFinalizers(), fixture.Finalizer) {
		t.Fatal("guard released while workload runs")
	}
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if fixture.Contains(binding.GetFinalizers(), fixture.Finalizer) || !fixture.Contains(binding.GetFinalizers(), "foreign.example/keep") {
		t.Fatal(binding.GetFinalizers())
	}
}

func TestProductionConflictValidationIsScopedToWorkloadNamespace(t *testing.T) {
	for _, namespace := range []string{"other", "team"} {
		t.Run(namespace, func(t *testing.T) {
			r, c, _, source := fixture.CanonicalStageFixture(t)
			other := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: r.Config.Namespace, Name: "malformed", Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": namespace, "identity.yaml": "[invalid"}}
			if err := c.Create(context.Background(), other); err != nil {
				t.Fatal(err)
			}
			fixture.CanonicalReconcile(t, r, source.Name)
			got := &corev1.ConfigMap{}
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(source), got); err != nil {
				t.Fatal(err)
			}
			if namespace == "other" && got.Annotations["ioc.cisco.com/phase"] == "Suspended" {
				t.Fatal(got.Annotations)
			}
			if namespace == "team" && got.Annotations["ioc.cisco.com/phase"] != "Suspended" {
				t.Fatal(got.Annotations)
			}
		})
	}
}

func TestProductionRetirementWaitsForLastPodAndCleansDeletedBinding(t *testing.T) {
	ctx := context.Background()
	r, c, dep, source := fixture.CanonicalStageFixture(t)
	binding := fixture.Object(fixture.BindingGVK, "team", fixture.BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "old-pod", Namespace: "team", Labels: map[string]string{fixture.OwnerLabel: binding.GetName()}}}
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, source); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal("released binding with live Pod", err)
	}
	requests := (&watches.Mapper{Reader: r, Config: r.Config}).Requests(ctx, pod)
	if len(requests) != 1 || requests[0].Name != fixture.IdentityRequestPrefix+source.Name {
		t.Fatal("retirement event lost", requests)
	}
	if err := c.Delete(ctx, pod); err != nil {
		t.Fatal(err)
	}
	for _, request := range requests {
		if _, err := r.Reconcile(ctx, request); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); !apierrors.IsNotFound(err) {
		t.Fatal("binding remained terminating", err)
	}
}

func TestProductionRetirementRetainsUnlabelledOwnedPod(t *testing.T) {
	ctx := context.Background()
	r, c, dep, pod, source := fixture.CanonicalPodFixture(t)
	binding := fixture.Object(fixture.BindingGVK, dep.Namespace, fixture.BindingName(source.Name, dep.Name))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	pod.Labels = nil
	if err := c.Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, source); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	fixture.CanonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal("released guard for owned Pod with changed labels", err)
	}
	if !fixture.Contains(binding.GetFinalizers(), fixture.Finalizer) {
		t.Fatal("released guard for owned Pod with changed labels")
	}
}
