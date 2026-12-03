// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package fixture

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	operator "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	activation "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/activation"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	openruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/runtime"
	shadiadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi"
	shadiruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/shadi/runtime"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

// Start with native application input so prerequisite failures exercise the
// production entry point before any generated workload has been staged.
func CanonicalInputFixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *corev1.ConfigMap) {
	t.Helper()
	r, c, dep, _ := Fixture(t)
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	dep.Spec.Template.Spec.ServiceAccountName = "source"
	dep.Spec.Template.Spec.SecurityContext = QualifiedApplicationTestSecurityContext()
	dep.Spec.Template.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{AllowPrivilegeEscalation: BoolPointer(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "OPENAI_BASE_URL", Value: "http://provider:8000/v1"}}
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: r.Config.Namespace, Name: "canonical", UID: "config-uid", Labels: map[string]string{IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "envoy", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-src\nexternal_destinations:\n- setting: OPENAI_BASE_URL\n  agent_id: canonical-provider\n"}}
	if err := c.Create(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	return r, c, dep, source
}

func CanonicalPodFixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *corev1.Pod, *corev1.ConfigMap) {
	t.Helper()
	r, c, dep, source := CanonicalStageFixture(t)
	r.Probe = QualificationProbe{}
	binding := Object(BindingGVK, dep.Namespace, BindingName(source.Name, dep.Name))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	binding.SetUID("binding-uid")
	if err := c.Update(context.Background(), binding); err != nil {
		t.Fatal(err)
	}
	CanonicalReconcile(t, r, source.Name)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	controller := true
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: dep.Namespace, UID: "rs-uid", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: dep.UID, Controller: &controller}}}}
	if err := c.Create(context.Background(), rs); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "agent-a", Namespace: dep.Namespace, UID: "pod-uid", Labels: dep.Spec.Template.Labels, Annotations: dep.Spec.Template.Annotations, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: *dep.Spec.Template.Spec.DeepCopy(), Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.2"}}, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "istio-proxy", SecurityContext: QualifiedProxyTestSecurityContext(), Image: r.Config.Release.ProxyImage, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-pod", MountPath: "/etc/sidecar/pod", ReadOnly: true}, {Name: "ioc-profile", MountPath: "/etc/sidecar/profile", ReadOnly: true}, {Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins", ReadOnly: true}, {Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm", ReadOnly: true}, {Name: "ioc-api", MountPath: "/etc/sidecar/api", ReadOnly: true}}})
	optest.SignGuardReceipt(t, pod)
	if err := c.Create(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	CanonicalReconcile(t, r, source.Name)
	return r, c, dep, pod, source
}

func CanonicalStageFixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *corev1.ConfigMap) {
	t.Helper()
	r, c, dep, _ := Fixture(t)
	c = &canonicalResourceClient{Client: c}
	r.Client = c
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	dep.Spec.Template.Spec.ServiceAccountName = "source"
	disabled := false
	dep.Spec.Template.Spec.SecurityContext = QualifiedApplicationTestSecurityContext()
	dep.Spec.Template.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	dep.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "OPENAI_BASE_URL", Value: "http://provider:8000/v1"}}
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "operator", Name: "canonical", UID: "config-uid", Labels: map[string]string{IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "envoy", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-src\nexternal_destinations:\n- setting: OPENAI_BASE_URL\n  agent_id: canonical-provider\n"}}
	if err := c.Create(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	CanonicalReconcile(t, r, cm.Name)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), dep)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(cm), cm)
	return r, c, dep, cm
}

type canonicalResourceClient struct{ client.Client }

func (c *canonicalResourceClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	// The fake client assigns resource versions but not API-generated UIDs.
	if obj.GetLabels()[OwnerLabel] != "" && obj.GetUID() == "" {
		obj.SetUID(uuid.NewUUID())
	}
	return c.Client.Create(ctx, obj, opts...)
}

func CanonicalReconcile(t *testing.T, r *Reconciler, name string) {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: r.Config.Namespace, Name: IdentityRequestPrefix + name}}); err != nil {
		t.Fatal(err)
	}
}

type NativeOnlyProbe struct{}

func (NativeOnlyProbe) Check(context.Context, corev1.Pod, Release) (bool, bool, error) {
	return true, false, nil
}

type QualificationProbe struct{}

func (QualificationProbe) Check(context.Context, corev1.Pod, Release) (bool, bool, error) {
	return true, true, nil
}

type Reconciler = operator.Reconciler

type Config = common.Config

type Release = common.Release

const IdentityConfigLabel = operator.IdentityConfigLabel

const IdentityRequestPrefix = "identity:"

const CanonicalSourceAnnotation = kube.SourceAnnotation

const Finalizer = kube.Finalizer

const OwnerLabel = kube.OwnerLabel

const HashAnnotation = kube.HashAnnotation

const ShadiCredentialEpoch = "ioc.cisco.com/shadi-credential-epoch"

var Object = kube.Object

var BindingName = kube.BindingName

var BindingGVK = kube.BindingGVK

var Contains = kube.Contains

var Condition = kube.Condition

var ResourceGVKs = envoyadapter.ResourceGVKs

var ReleaseBundle = optest.Release

var RuntimeValues = optest.RuntimeValues

var QualifiedProxyTestSecurityContext = optest.QualifiedProxySecurityContext

var QualifiedApplicationTestSecurityContext = optest.QualifiedApplicationSecurityContext

var ValidateAdmittedLocalArtifacts = envoyadapter.ValidateAdmittedLocalArtifacts

var PatchTemplate = envoyadapter.PatchTemplate

var UserVolume = envoyadapter.UserVolume

var UserMount = envoyadapter.UserMount

var ProxyConfigAnnotation = envoyadapter.ProxyConfigAnnotation

var ParseCanonicalProfile = envoyadapter.ParseCanonicalProfile

func BoolPointer(v bool) *bool { return &v }

func Fixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *unstructured.Unstructured) {
	c, cfg, dep := optest.Fixture(t)
	return &Reconciler{Client: c, Config: cfg}, c, dep, nil
}

var ParseProfile = envoyadapter.ParseProfile

func ShadiRuntime(r *Reconciler) *shadiruntime.Runtime {
	return &shadiruntime.Runtime{Client: r, Config: r.Config, Probe: r.Probe, Revoke: func(ctx context.Context, b *unstructured.Unstructured, phase string) error {
		return (&activation.Writer{Client: r, Config: r.Config}).Write(ctx, b, nil, true, phase)
	}}
}

func OpenShellRuntime(r *Reconciler) *openruntime.Runtime {
	transport, _ := r.Probe.(native.CommandTransport)
	return &openruntime.Runtime{Client: r, Config: r.Config, Native: &native.Client{Transport: transport}, Revoke: func(ctx context.Context, b *unstructured.Unstructured, phase string) error {
		return (&activation.Writer{Client: r, Config: r.Config}).Write(ctx, b, nil, true, phase)
	}}
}

var Hash = common.Hash

var ConfigurationHash = common.ConfigurationHash

var ShadiDirectoryName = shadiadapter.DirectoryName

var CanonicalSHADiVerifier = shadiruntime.Verifier

var CanonicalSHADiTemplate = shadiruntime.Template

var OpenShellService = nativeopenshell.Service

var OpenShellDeployment = nativeopenshell.Deployment

var SignGuardReceipt = optest.SignGuardReceipt
