// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestCanonicalTopologyUsesDeclaredIDsAndPreservesAddresses(t *testing.T) {
	r, c, source, _ := fixture(t)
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
	profiles, _, err := r.buildCanonicalProfiles(context.Background(), "team", ids)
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
	r, c, source, _ := fixture(t)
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
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "operator", Name: "identity-one", UID: "config-uid", Labels: map[string]string{IdentityConfigLabel: "true"}}, Data: map[string]string{"namespace": "team", "adapter": "envoy", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-src\nexternal_destinations:\n- setting: OPENAI_BASE_URL\n  agent_id: canonical-provider\n"}}
	if err := c.Create(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "operator", Name: identityRequestPrefix + cm.Name}}); err != nil {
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
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: BindingName(cm.Name, "agent") + "-profile"}, profile); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(profile.Data["sidecar-spec.yaml"], "canonical-provider") {
		t.Fatal("generated routes absent")
	}
}

func canonicalStageFixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *corev1.ConfigMap) {
	t.Helper()
	r, c, dep, _ := fixture(t)
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	dep.Spec.Template.Spec.ServiceAccountName = "source"
	disabled := false
	dep.Spec.Template.Spec.SecurityContext = qualifiedApplicationTestSecurityContext()
	dep.Spec.Template.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "OPENAI_BASE_URL", Value: "http://provider:8000/v1"}}
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "operator", Name: "canonical", UID: "config-uid", Labels: map[string]string{IdentityConfigLabel: "true"}}, Data: map[string]string{"namespace": "team", "adapter": "envoy", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-src\nexternal_destinations:\n- setting: OPENAI_BASE_URL\n  agent_id: canonical-provider\n"}}
	if err := c.Create(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(cm), cm)
	return r, c, dep, cm
}
func canonicalReconcile(t *testing.T, r *Reconciler, name string) {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: identityRequestPrefix + name}}); err != nil {
		t.Fatal(err)
	}
}

func TestCanonicalStableObservationDoesNotRolloutAndIDChangeFences(t *testing.T) {
	r, c, dep, cm := canonicalStageFixture(t)
	before, _ := json.Marshal(dep.Spec)
	canonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep)
	after, _ := json.Marshal(dep.Spec)
	if string(before) != string(after) {
		t.Fatal("stable identity caused a rollout")
	}
	binding := Object(BindingGVK, "team", BindingName(cm.Name, "agent"))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	oldHash, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	cm.Data["identity.yaml"] = strings.Replace(cm.Data["identity.yaml"], "canonical-src", "replacement-src", 1)
	if err := c.Update(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, cm.Name)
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
	r, c, dep, cm := canonicalStageFixture(t)
	r.Probe = nativeOnlyProbe{}
	binding := Object(BindingGVK, "team", BindingName(cm.Name, "agent"))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	binding.SetUID("binding-uid")
	if err := c.Update(context.Background(), binding); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep)
	controller := true
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: dep.Namespace, UID: "rs-uid", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: dep.UID, Controller: &controller}}}}
	if err := c.Create(context.Background(), rs); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "actual", Namespace: dep.Namespace, UID: "pod-uid", Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: *dep.Spec.Template.Spec.DeepCopy(), Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.2"}}, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "istio-proxy", SecurityContext: qualifiedProxyTestSecurityContext(), Image: r.Config.Release.ProxyImage, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "ioc-profile", MountPath: "/etc/sidecar/profile", ReadOnly: true}, {Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins", ReadOnly: true}, {Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}}})
	if err := c.Create(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding)
	grant, _, _ := unstructured.NestedMap(binding.Object, "status", "runtimeGate")
	pods, _ := grant["pods"].(map[string]interface{})
	if len(pods) != 1 || pods["pod-uid"] == nil || grant["revoked"] != false {
		t.Fatalf("actual qualified Pod did not get its own lease: %+v", grant)
	}
	// An unrelated invalid deployment input must not revoke an active MAS.
	other := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "other-invalid", Namespace: r.Config.Namespace, Labels: map[string]string{IdentityConfigLabel: "true"}}, Data: map[string]string{"namespace": "unrelated", "identity.yaml": "[invalid"}}
	if err := c.Create(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, cm.Name)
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
	canonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding)
	grant, _, _ = unstructured.NestedMap(binding.Object, "status", "runtimeGate")
	phase, _, _ := unstructured.NestedString(binding.Object, "status", "phase")
	if grant["revoked"] != true || phase != "Retired" {
		t.Fatal("removed configuration did not retire activation")
	}
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep)
	if dep.Spec.Template.Labels[ownerLabel] == "" {
		t.Fatal("retirement removed interception from a running workload")
	}
}

func TestCanonicalWatchesNativeTopologyAndUsesExactRuntimeRBAC(t *testing.T) {
	r, c, dep, cm := canonicalStageFixture(t)
	for _, object := range []client.Object{&corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "peer"}}, &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "endpoints"}}, &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "rs"}}} {
		requests := r.requestsForObject(context.Background(), object)
		if len(requests) != 1 || requests[0].Name != identityRequestPrefix+cm.Name {
			t.Fatalf("native topology did not enqueue canonical identity: %+v", requests)
		}
	}
	role := &rbacv1.Role{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: dep.Namespace, Name: BindingName(cm.Name, dep.Name) + "-runtime"}, role); err != nil {
		t.Fatal(err)
	}
	if len(role.Rules) != 1 || len(role.Rules[0].Verbs) != 1 || role.Rules[0].Verbs[0] != "get" || len(role.Rules[0].ResourceNames) != 1 || role.Rules[0].ResourceNames[0] != BindingName(cm.Name, dep.Name) {
		t.Fatalf("runtime token can read other bindings: %+v", role.Rules)
	}
	if dep.Spec.Template.Spec.AutomountServiceAccountToken == nil || *dep.Spec.Template.Spec.AutomountServiceAccountToken {
		t.Fatal("application receives automatic service account token")
	}
}

type nativeOnlyProbe struct{}

func (nativeOnlyProbe) Check(context.Context, corev1.Pod, Release) (bool, bool, error) {
	return true, false, nil
}

func TestCanonicalIdentityKindChangeClearsOppositeID(t *testing.T) {
	_, _, dep, _ := fixture(t)
	if err := patchCanonicalEnvironment(dep, reconciler.WorkloadIdentity{Kind: reconciler.AgentResource, AgentID: "owner-agent"}, "owner-mas"); err != nil {
		t.Fatal(err)
	}
	if err := patchCanonicalEnvironment(dep, reconciler.WorkloadIdentity{Kind: reconciler.MCPResource, MCPServerID: "owner-tools"}, "owner-mas"); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, env := range dep.Spec.Template.Spec.Containers[0].Env {
		values[env.Name] = env.Value
	}
	if values["AGENT_ID"] != "" || values["MCP_SERVER_ID"] != "owner-tools" {
		t.Fatal("prior agent identity survived MCP role update")
	}
	if err := patchCanonicalEnvironment(dep, reconciler.WorkloadIdentity{Kind: reconciler.AgentResource, AgentID: "replacement-agent"}, "owner-mas"); err != nil {
		t.Fatal(err)
	}
	for _, env := range dep.Spec.Template.Spec.Containers[0].Env {
		values[env.Name] = env.Value
	}
	if values["MCP_SERVER_ID"] != "" || values["AGENT_ID"] != "replacement-agent" {
		t.Fatal("prior MCP identity survived agent role update")
	}
}

func TestDeletingCanonicalWorkloadIsNotHealthyInventory(t *testing.T) {
	r, c, dep, _ := fixture(t)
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
	if profiles, _, err := r.buildCanonicalProfiles(context.Background(), "team", ids); err == nil || profiles != nil {
		t.Fatal("terminating source owner remained eligible for a renewed generation")
	}
}
