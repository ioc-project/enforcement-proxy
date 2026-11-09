// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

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

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func shadiFixture(t *testing.T) (*Reconciler, reconciler.IdentityConfig, reconciler.HTTPPlan, reconciler.SHADiOptions, map[string]*appsv1.Deployment, map[string]string) {
	t.Helper()
	r, c, app, _ := fixture(t)
	ctx := context.Background()
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = networkingv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	app.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "MCP_SERVER_URL", Value: "http://tool-service:8001/mcp"}, {Name: "SHADI_MCP_HOST_SERVICE", Value: "planner-mcp"}, {Name: "SHADI_MCP_TOOLS", Value: `["calculate"]`}}
	if err := c.Update(ctx, app); err != nil {
		t.Fatal(err)
	}
	tool := app.DeepCopy()
	tool.Name = "tools"
	tool.UID = "tools-uid"
	tool.ResourceVersion = ""
	tool.Spec.Selector.MatchLabels = map[string]string{"app": "tools"}
	tool.Spec.Template.Labels = map[string]string{"app": "tools"}
	tool.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "SHADI_MCP_HOST_SERVICE", Value: "tools-host"}, {Name: "MCP_SERVER_HOST", Value: "127.0.0.1"}}
	if err := c.Create(ctx, tool); err != nil {
		t.Fatal(err)
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "tool-service", Namespace: "team"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "tools"}, Ports: []corev1.ServicePort{{Port: 8001, TargetPort: intstr.FromInt(8001)}}}}
	if err := c.Create(ctx, service); err != nil {
		t.Fatal(err)
	}
	ids := reconciler.IdentityConfig{Workspace: "default", MASID: "canonical-mas", Workloads: []reconciler.WorkloadIdentity{{Reference: "kubernetes:team/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "canonical-agent"}, {Reference: "kubernetes:team/Deployment:tools", Kind: reconciler.MCPResource, MCPServerID: "canonical-tools"}}}
	model, deps, members, err := r.canonicalSHADiModel(ctx, "team", ids, "binding")
	if err != nil {
		t.Fatal(err)
	}
	opts := reconciler.SHADiOptions{Installation: "installation", Epoch: "installation:binding-uid:1", OutputDirectory: "/var/run/generated", VerifierService: "binding-verifier", VerifierHost: "binding-verifier", ListenerPort: 8443, WorkloadServices: map[string]string{}, QualifiedIPC: true}
	for name, member := range members {
		opts.WorkloadServices[member.Reference] = name
	}
	plan, err := reconciler.BuildSHADiPlan(ids, model, opts)
	if err != nil {
		t.Fatal(err)
	}
	images := map[string]string{}
	for _, key := range []string{"SHADI_HOST_IMAGE", "SHADI_MCP_HOST_IMAGE", "SHADI_VERIFIER_IMAGE"} {
		images[key] = "registry/qualified@sha256:" + strings.Repeat("a", 64)
	}
	return r, ids, plan, opts, deps, images
}

func TestCanonicalSHADiPlansCanonicalMCPAndPrivatePlacement(t *testing.T) {
	_, ids, plan, _, deps, images := shadiFixture(t)
	if len(plan.SHADi.Routes) != 1 || plan.SHADi.Routes[0].Protocol != "mcp" {
		t.Fatal("missing native MCP generated route")
	}
	if plan.SHADi.Hosts["tools-host"].Identity.AgentID != "canonical-tools" {
		t.Fatal("MCP canonical ID replaced with host alias")
	}
	var member reconciler.WorkloadIdentity
	for _, entry := range ids.Workloads {
		if entry.Kind == reconciler.AgentResource {
			member = entry
		}
	}
	next, err := canonicalSHADiTemplate(deps["agent"], member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	if next.Spec.Template.Spec.AutomountServiceAccountToken == nil || *next.Spec.Template.Spec.AutomountServiceAccountToken {
		t.Fatal("application has automatic API token")
	}
	if len(next.Spec.Template.Spec.InitContainers) != 1 || next.Spec.Template.Spec.InitContainers[0].Name != shadiInitName("planner-mcp") {
		t.Fatal("missing trusted credential wait initializer")
	}
	host := next.Spec.Template.Spec.Containers[1]
	if host.VolumeMounts[0].MountPath != "/credentials" || !host.VolumeMounts[0].ReadOnly {
		t.Fatal("host credential mount is not private read-only")
	}
	app := next.Spec.Template.Spec.Containers[0]
	foundIPC := false
	for _, m := range app.VolumeMounts {
		if strings.HasPrefix(m.Name, "shadi-cred-") || m.Name == "ioc-api" {
			t.Fatal("application received trusted credentials")
		}
		if m.MountPath == "/run/mcp" {
			foundIPC = true
		}
	}
	if !foundIPC {
		t.Fatal("missing supported application IPC integration")
	}
	again, err := canonicalSHADiTemplate(next, member, ids.MASID, "binding", plan, images)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(next.Spec.Template, again.Spec.Template) {
		t.Fatal("stable setup rolls workload on each poll")
	}
}

func TestCanonicalSHADiVerifierHasOnlyNameScopedRuntimeToken(t *testing.T) {
	r, _, plan, _, _, images := shadiFixture(t)
	verifier := canonicalSHADiVerifier("team", "binding", plan, images)
	if err := r.ensureCanonicalRuntimeAccess(context.Background(), verifier, "binding"); err != nil {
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

func (p *shadiInstallerFixture) Check(context.Context, corev1.Pod, Release) (bool, bool, error) {
	return false, false, nil
}
func (p *shadiInstallerFixture) InstallSHADiCredentials(_ context.Context, _ corev1.Pod, _ string, files map[string][]byte) error {
	p.calls++
	p.directories = append(p.directories, files)
	return p.err
}

func shadiPhysicalFixture(t *testing.T, installer *shadiInstallerFixture) (*Reconciler, reconciler.HTTPPlan, reconciler.SHADiOptions, map[string]*appsv1.Deployment, map[string][]byte) {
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
	signer := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "ioc-shadi-signer-" + hash([]byte(opts.Installation))[:20], Namespace: r.Config.Namespace}, Data: map[string][]byte{"ca.crt": ca, "ca.key": key}}
	if err := r.Create(ctx, signer); err != nil {
		t.Fatal(err)
	}
	stable, _, err := reconciler.IssueSHADiArtifacts(plan, opts, ca, key, &runtimegate.Reference{Kubernetes: &runtimegate.KubernetesConfig{Namespace: "team", Binding: "binding", BindingUID: "binding-uid", Epoch: "installation:binding-uid", Generation: plan.Generation, PodUIDPath: "/uid", TokenPath: "/token", CAPath: "/ca"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range ids.Workloads {
		name, _ := canonicalWorkloadName(member.Reference, "team")
		dep, err := canonicalSHADiTemplate(deps[name], member, ids.MASID, "binding", plan, images)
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
		pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: dep.Spec.Template.Spec.InitContainers[0].Name, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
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
	_, complete, err := r.canonicalSHADiPhysical(ctx, "binding", plan, opts, deps, stable)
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
	if err := r.List(ctx, receipts, client.InNamespace(r.Config.Namespace), client.MatchingLabels{ownerLabel: "binding"}); err != nil {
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
	registry, complete, err := r.canonicalSHADiPhysical(ctx, "binding", plan, opts, deps, stable)
	if err == nil || complete || len(registry) != 0 {
		t.Fatal("lost acknowledgement was accepted")
	}
	receipts := &corev1.SecretList{}
	if err := r.List(ctx, receipts, client.InNamespace(r.Config.Namespace), client.MatchingLabels{ownerLabel: "binding"}); err != nil {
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
	binding := Object(BindingGVK, "team", "binding")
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
	registry, complete, err = r.canonicalSHADiPhysical(ctx, "binding", plan, opts, deps, stable)
	if err != nil || complete || len(registry) != 0 || deletes != 0 {
		t.Fatal("unowned unacknowledged Pod was replaced or qualified")
	}
	pod.OwnerReferences = owners
	if err := base.Update(ctx, &pod); err != nil {
		t.Fatal(err)
	}
	registry, complete, err = r.canonicalSHADiPhysical(ctx, "binding", plan, opts, deps, stable)
	if err == nil || complete || len(registry) != 0 || deletes != 1 {
		t.Fatalf("expected safe replacement conflict, got complete=%v err=%v deletes=%d", complete, err, deletes)
	}
	if err := base.Get(ctx, client.ObjectKeyFromObject(&pod), &corev1.Pod{}); err != nil {
		t.Fatal("conflict deleted Pod")
	}
	conflict = false
	registry, complete, err = r.canonicalSHADiPhysical(ctx, "binding", plan, opts, deps, stable)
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
	if err := base.Create(ctx, &pod); err != nil {
		t.Fatal(err)
	}
	_, complete, err = r.canonicalSHADiPhysical(ctx, "binding", plan, opts, deps, stable)
	if err != nil || complete {
		t.Fatalf("replacement installation failed or prematurely qualified: %v", err)
	}
	if err := base.List(ctx, receipts, client.InNamespace(r.Config.Namespace), client.MatchingLabels{ownerLabel: "binding"}); err != nil {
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
	registry, complete, err = r.canonicalSHADiPhysical(ctx, "binding", plan, opts, deps, stable)
	if err != nil || !complete || len(registry) != len(plan.SHADi.Hosts) {
		t.Fatalf("new acknowledged physical generation failed qualification: complete=%v err=%v", complete, err)
	}
}

func TestCanonicalSHADiDoesNotQualifyGenerationWithoutPods(t *testing.T) {
	r, _, plan, _, deps, images := shadiFixture(t)
	verifier := canonicalSHADiVerifier("team", "binding", plan, images)
	if err := r.Create(context.Background(), verifier); err != nil {
		t.Fatal(err)
	}
	_, active, err := r.qualifyCanonicalSHADi(context.Background(), "binding", plan, deps, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if active {
		t.Fatal("configuration-only generation became active")
	}
}

func TestCanonicalSHADiQualifiesOnlyMatchingReadyPhysicalGeneration(t *testing.T) {
	r, ids, plan, _, deps, images := shadiFixture(t)
	ctx := context.Background()
	for _, member := range ids.Workloads {
		name, _ := canonicalWorkloadName(member.Reference, "team")
		next, err := canonicalSHADiTemplate(deps[name], member, ids.MASID, "binding", plan, images)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Update(ctx, next); err != nil {
			t.Fatal(err)
		}
		deps[name] = next
	}
	verifier := canonicalSHADiVerifier("team", "binding", plan, images)
	verifier.UID = "verifier-uid"
	if err := r.Create(ctx, verifier); err != nil {
		t.Fatal(err)
	}
	owners := map[string]*appsv1.Deployment{}
	for name, dep := range deps {
		owners[name] = dep
	}
	owners[verifier.Name] = verifier
	podByOwner := map[string]*corev1.Pod{}
	index := 1
	for name, dep := range owners {
		dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}
		if err := r.Status().Update(ctx, dep); err != nil {
			t.Fatal(err)
		}
		controller := true
		rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: name + "-rs", Namespace: "team", UID: types.UID(name + "-rs-uid"), OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: name, UID: dep.UID, Controller: &controller}}}}
		if err := r.Create(ctx, rs); err != nil {
			t.Fatal(err)
		}
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name + "-ready", Namespace: "team", UID: types.UID(name + "-ready-uid"), Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: dep.Spec.Template.Spec, Status: corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "10.0.0." + string(rune('0'+index))}}}}
		index++
		for _, c := range pod.Spec.Containers {
			pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{Name: c.Name, Ready: true})
		}
		for _, c := range pod.Spec.InitContainers {
			pod.Status.InitContainerStatuses = append(pod.Status.InitContainerStatuses, corev1.ContainerStatus{Name: c.Name, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}})
		}
		if err := r.Create(ctx, pod); err != nil {
			t.Fatal(err)
		}
		podByOwner[name] = pod
	}
	selected := map[string]struct {
		owner string
		port  int
	}{"binding-verifier": {verifier.Name, 8443}}
	for name, h := range plan.SHADi.Hosts {
		if h.Role != "client" {
			selected[name] = struct {
				owner string
				port  int
			}{h.Workload, h.ListenPort}
		}
	}
	for name, target := range selected {
		dep := owners[target.owner]
		pod := podByOwner[target.owner]
		service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", Labels: map[string]string{ownerLabel: "binding"}}, Spec: corev1.ServiceSpec{Selector: dep.Spec.Selector.MatchLabels, Ports: []corev1.ServicePort{{Port: int32(target.port), TargetPort: intstr.FromInt(target.port)}}}}
		if err := r.Create(ctx, service); err != nil {
			t.Fatal(err)
		}
		slice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: name + "-endpoints", Namespace: "team", Labels: map[string]string{discoveryv1.LabelServiceName: name}}, AddressType: discoveryv1.AddressTypeIPv4, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{pod.Status.PodIPs[0].IP}, Conditions: discoveryv1.EndpointConditions{Ready: boolPointer(true)}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: pod.Namespace, Name: pod.Name, UID: pod.UID}}}}
		if err := r.Create(ctx, slice); err != nil {
			t.Fatal(err)
		}
	}
	grant, active, err := r.qualifyCanonicalSHADi(ctx, "binding", plan, deps, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if !active || len(grant) != 3 {
		t.Fatalf("complete matching physical generation did not qualify: active=%v grants=%d", active, len(grant))
	}
	pod := podByOwner["agent"]
	pod.Spec.Containers[0].VolumeMounts = append(pod.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: "ioc-api", MountPath: "/stolen-api"})
	if err := r.Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	if _, active, err := r.qualifyCanonicalSHADi(ctx, "binding", plan, deps, verifier); err != nil || active {
		t.Fatalf("admission drift was not rejected: active=%v error=%v", active, err)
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
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "declared-warehouse", Namespace: r.Config.Namespace, UID: "source-uid", Labels: map[string]string{IdentityConfigLabel: "true"}}, Data: map[string]string{"namespace": "team", "adapter": "shadi", "identity.yaml": string(raw)}}
	if err := r.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	name := "ioc-shadi-" + hash([]byte(r.Config.Installation + "|team|" + string(source.UID)))[:20]
	binding := Object(BindingGVK, "team", name)
	binding.SetUID("binding-uid")
	binding.SetAnnotations(map[string]string{canonicalSourceAnnotation: source.Name, shadiCredentialEpoch: "1"})
	binding.SetLabels(map[string]string{ownerLabel: name})
	binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "pending"}
	if err := r.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reconcileCanonicalSHADi(ctx, source, ids); err != nil {
		t.Fatal(err)
	}
	app := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: "team", Name: "agent"}, app); err != nil {
		t.Fatal(err)
	}
	if len(app.Spec.Template.Spec.InitContainers) != 1 || len(app.Spec.Template.Spec.Containers) != 2 {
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
	if _, err := r.reconcileCanonicalSHADi(ctx, source, ids); err != nil {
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
}

func TestCanonicalSHADiGrantRequiresFreshAuthoritativeObservation(t *testing.T) {
	for _, scenario := range []string{"missing", "expired", "replaced", "binding-deleting", "current"} {
		t.Run(scenario, func(t *testing.T) {
			r, ids, _, _, _, _ := shadiFixture(t)
			ctx := context.Background()
			source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "canonical", Namespace: r.Config.Namespace, UID: "source-uid"}, Data: map[string]string{"adapter": "shadi"}}
			if err := r.Create(ctx, source); err != nil {
				t.Fatal(err)
			}
			binding := Object(BindingGVK, "team", "shadi-binding")
			binding.SetUID("binding-uid")
			binding.Object["spec"] = map[string]interface{}{"configurationHash": "generation"}
			binding.Object["status"] = map[string]interface{}{"coverage": map[string]interface{}{"mediated": int64(3), "unsupported": []interface{}{"LLM/provider connections remain direct"}}}
			if err := r.Create(ctx, binding); err != nil {
				t.Fatal(err)
			}
			observedAt := time.Now()
			if scenario != "missing" {
				r.canonical = &canonicalContext{source: source.DeepCopy(), ids: ids, observedAt: observedAt}
			}
			if scenario == "expired" {
				r.canonical.observedAt = time.Now().Add(-31 * time.Second)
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
			err := r.writeCanonicalSHADiGrant(ctx, source, binding, map[string][]string{"pod-uid": {"10.0.0.1"}}, false, "Active")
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
			r, c, _, source := canonicalStageFixture(t)
			ctx := context.Background()
			binding := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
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
			canonicalReconcile(t, r, source.Name)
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
	r, c, _, source := canonicalStageFixture(t)
	ctx := context.Background()
	binding := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
	desired := map[string]reconciler.WorkloadIdentity{"agent": {Reference: "kubernetes:other/Deployment:agent", Kind: reconciler.AgentResource, AgentID: "canonical-src"}}
	if err := r.retireCanonical(ctx, source.Name, desired); err != nil {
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
			r, c, dep, source := canonicalStageFixture(t)
			ctx := context.Background()
			binding := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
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
			canonicalReconcile(t, r, source.Name)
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
			r.Probe = nativeOnlyProbe{}
			controller := true
			rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "replacement-rs", Namespace: dep.Namespace, UID: "replacement-rs-uid", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: dep.Name, UID: dep.UID, Controller: &controller}}}}
			if err := c.Create(ctx, rs); err != nil {
				t.Fatal(err)
			}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "replacement-pod", Namespace: dep.Namespace, UID: "replacement-pod-uid", Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: *dep.Spec.Template.Spec.DeepCopy(), Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.3"}}, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
			pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "istio-proxy", SecurityContext: qualifiedProxyTestSecurityContext(), Image: r.Config.Release.ProxyImage, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "ioc-profile", MountPath: "/etc/sidecar/profile", ReadOnly: true}, {Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins", ReadOnly: true}, {Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}}})
			if err := c.Create(ctx, pod); err != nil {
				t.Fatal(err)
			}
			canonicalReconcile(t, r, source.Name)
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
	r, c, dep, source := canonicalStageFixture(t)
	ctx := context.Background()
	binding := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, dep); err != nil {
		t.Fatal(err)
	}
	dep.UID = "replacement-owner"
	dep.ResourceVersion = ""
	dep.Spec.Template.Labels[ownerLabel] = "another-binding"
	if err := c.Create(ctx, dep); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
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
	if dep.Spec.Template.Labels[ownerLabel] != "another-binding" {
		t.Fatal("replacement stole another binding's template")
	}
}

func TestCanonicalSHADiSourceRecreationReusesOnlyItsProtectedBinding(t *testing.T) {
	r, ids, _, _, _, images := shadiFixture(t)
	ctx := context.Background()
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "declared-shadi", Namespace: r.Config.Namespace, UID: "original-source", Labels: map[string]string{IdentityConfigLabel: "true"}}, Data: map[string]string{"namespace": "team", "adapter": "shadi"}}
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
	name := "ioc-shadi-" + hash([]byte(r.Config.Installation + "|team|" + string(source.UID)))[:20]
	binding := Object(BindingGVK, "team", name)
	binding.SetUID("protected-binding")
	binding.SetLabels(map[string]string{ownerLabel: name})
	binding.SetAnnotations(map[string]string{canonicalSourceAnnotation: source.Name, shadiCredentialEpoch: "1"})
	binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "pending"}
	if err := r.Create(ctx, binding); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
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
	canonicalReconcile(t, r, source.Name)
	if err := r.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	current, _, _ := unstructured.NestedString(binding.Object, "spec", "masUID")
	generation, _, _ := unstructured.NestedString(binding.Object, "spec", "configurationHash")
	if current != string(source.UID) || generation == oldGeneration || binding.GetAnnotations()[shadiCredentialEpoch] != "2" {
		t.Fatal("recreated source did not rotate and restage its protected binding")
	}
	bindings, err := r.canonicalBindings(ctx, source.Name)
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
			name := "ioc-shadi-" + hash([]byte(r.Config.Installation + "|team|original"))[:20]
			binding := Object(BindingGVK, "team", name)
			binding.SetUID("protected-binding")
			binding.SetLabels(map[string]string{ownerLabel: name})
			binding.SetAnnotations(map[string]string{canonicalSourceAnnotation: source.Name, shadiCredentialEpoch: "1"})
			binding.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": "original", "workloadName": source.Name, "deploymentUID": "original", "profileName": source.Name, "configurationHash": "pending"}
			if scenario == "borrowed" {
				binding.SetLabels(map[string]string{ownerLabel: "unrelated-binding"})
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
			if _, err := r.canonicalSHADiBinding(ctx, source); err == nil {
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
	r, c, _, source := canonicalStageFixture(t)
	ctx := context.Background()
	old := Object(BindingGVK, "team", BindingName(source.Name, "agent"))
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
		if object.GetObjectKind().GroupVersionKind() != BindingGVK || object.GetNamespace() != "other" {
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
	canonicalReconcile(t, r, source.Name)
	if !created {
		t.Fatal("replacement binding was not staged")
	}
}

func TestCanonicalInPlaceAdapterTransitionRetainsProtectionWithoutCompetingBinding(t *testing.T) {
	r, c, dep, source := canonicalStageFixture(t)
	ctx := context.Background()
	source.Data["adapter"] = "shadi"
	if err := c.Update(ctx, source); err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	if err := c.Get(ctx, client.ObjectKeyFromObject(source), source); err != nil {
		t.Fatal(err)
	}
	if source.Annotations["ioc.cisco.com/reason"] != "UnsupportedAdapterTransition" {
		t.Fatalf("in-place adapter boundary not reported: %v", source.Annotations)
	}
	bindings, err := r.canonicalBindings(ctx, source.Name)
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
	if dep.Spec.Template.Labels[ownerLabel] != bindings[0].GetName() {
		t.Fatal("old interception ownership was removed")
	}
}

func TestCanonicalSHADiToEnvoyTransitionDoesNotCreateCompetingNativeSetup(t *testing.T) {
	r, c, dep, source := canonicalStageFixture(t)
	ctx := context.Background()
	name := "ioc-shadi-" + hash([]byte(r.Config.Installation + "|team|" + string(source.UID)))[:20]
	old := Object(BindingGVK, "team", name)
	old.SetUID("prior-shadi-binding")
	old.SetAnnotations(map[string]string{canonicalSourceAnnotation: source.Name, shadiCredentialEpoch: "1"})
	old.SetLabels(map[string]string{ownerLabel: name})
	old.Object["spec"] = map[string]interface{}{"masName": source.Name, "masUID": string(source.UID), "workloadName": source.Name, "deploymentUID": string(source.UID), "profileName": source.Name, "configurationHash": "prior-shadi-generation"}
	if err := c.Create(ctx, old); err != nil {
		t.Fatal(err)
	}
	dep.Spec.Template.Labels[ownerLabel] = name
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	before, err := r.canonicalBindings(ctx, source.Name)
	if err != nil {
		t.Fatal(err)
	}
	canonicalReconcile(t, r, source.Name)
	after, err := r.canonicalBindings(ctx, source.Name)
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
	if dep.Spec.Template.Labels[ownerLabel] != name {
		t.Fatal("trusted-host ownership was stripped")
	}
}
