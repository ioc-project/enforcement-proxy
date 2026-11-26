// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package watches_test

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
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	operator "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	envoyadapter "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	optest "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/tests/support/operator"
)

// Start with native application input so prerequisite failures exercise the
// production entry point before any generated workload has been staged.
func canonicalInputFixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *corev1.ConfigMap) {
	t.Helper()
	r, c, dep, _ := fixture(t)
	_ = discoveryv1.AddToScheme(c.Scheme())
	_ = rbacv1.AddToScheme(c.Scheme())
	r.Config.Installation = "installation"
	r.Config.WorkloadNamespaces = []string{"team"}
	dep.Spec.Template.Spec.ServiceAccountName = "source"
	dep.Spec.Template.Spec.SecurityContext = qualifiedApplicationTestSecurityContext()
	dep.Spec.Template.Spec.Containers[0].SecurityContext = &corev1.SecurityContext{AllowPrivilegeEscalation: boolPointer(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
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
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "operator", Name: "canonical", UID: "config-uid", Labels: map[string]string{IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "envoy", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-src\nexternal_destinations:\n- setting: OPENAI_BASE_URL\n  agent_id: canonical-provider\n"}}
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

type nativeOnlyProbe struct{}

type qualificationProbe struct{}

type Reconciler = operator.Reconciler

type Config = common.Config

type Release = common.Release

const IdentityConfigLabel = operator.IdentityConfigLabel

const identityRequestPrefix = "identity:"

const canonicalSourceAnnotation = kube.SourceAnnotation

const finalizer = kube.Finalizer

const ownerLabel = kube.OwnerLabel

const hashAnnotation = kube.HashAnnotation

const shadiCredentialEpoch = "ioc.cisco.com/shadi-credential-epoch"

var Object = kube.Object

var BindingName = kube.BindingName

var BindingGVK = kube.BindingGVK

var contains = kube.Contains

var condition = kube.Condition

var resourceGVKs = envoyadapter.ResourceGVKs

var release = optest.Release

var runtimeValues = optest.RuntimeValues

var qualifiedProxyTestSecurityContext = optest.QualifiedProxySecurityContext

var qualifiedApplicationTestSecurityContext = optest.QualifiedApplicationSecurityContext

var validateAdmittedLocalArtifacts = envoyadapter.ValidateAdmittedLocalArtifacts

var patchTemplate = envoyadapter.PatchTemplate

var userVolume = envoyadapter.UserVolume

var userMount = envoyadapter.UserMount

var proxyConfigAnnotation = envoyadapter.ProxyConfigAnnotation

var parseCanonicalProfile = envoyadapter.ParseCanonicalProfile

func boolPointer(v bool) *bool { return &v }

func fixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *unstructured.Unstructured) {
	c, cfg, dep := optest.Fixture(t)
	return &Reconciler{Client: c, Config: cfg}, c, dep, nil
}

var parseProfile = envoyadapter.ParseProfile
