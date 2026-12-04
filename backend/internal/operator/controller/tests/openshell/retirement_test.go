// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	fixture "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/controller/tests/internal/fixture"
	nativeopenshell "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/native"
	openruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/state"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/openshell/topology"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
)

func TestPhysicalReplacementResumesRetirementBeforePublishingResources(t *testing.T) {
	ctx := context.Background()
	r, c, dep, _ := fixture.Fixture(t)
	r.Config.Installation, r.Config.WorkloadNamespaces = "installation", []string{"team"}
	image := "example.invalid/runtime@sha256:" + strings.Repeat("a", 64)
	dep.Spec.Template.Annotations = nil
	dep.Spec.Template.Spec.Containers[0].Image = image
	dep.Spec.Template.Spec.Containers[0].Command = []string{"/bin/sleep", "3600"}
	dep.Spec.Template.Spec.Containers[0].Env = nil
	dep.Spec.Template.Spec.Containers[0].ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/bin/true"}}}}
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: r.Config.Namespace, UID: "source-uid", Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "openshell", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-agent\n"}}
	if err := c.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	runtime := &corev1.ConfigMap{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
		t.Fatal(err)
	}
	runtime.Data["OPENSHELL_CNI_QUALIFIED"] = "true"
	for _, key := range []string{"OPENSHELL_GATEWAY_IMAGE", "OPENSHELL_SANDBOX_IMAGE", "OPENSHELL_SUPERVISOR_IMAGE", "OPENSHELL_CLIENT_IMAGE", "OPENSHELL_MIDDLEWARE_IMAGE"} {
		runtime.Data[key] = image
	}
	if err := c.Update(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	name := "ioc-openshell-" + fixture.Hash([]byte("installation|team|source"))[:18]
	b := kube.Object(kube.BindingGVK, "team", name)
	b.SetUID("binding-uid")
	b.SetLabels(map[string]string{kube.OwnerLabel: name})
	b.SetAnnotations(map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", kube.SourceAnnotation: source.Name, "ioc.cisco.com/openshell-source": "true"})
	ids, err := reconciler.DecodeIdentity(strings.NewReader(source.Data["identity.yaml"]))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := (&topology.Builder{Reader: c, Config: r.Config}).Build(ctx, source, ids, runtime.Data, name)
	if err != nil {
		t.Fatal(err)
	}
	b.Object["spec"] = map[string]any{"configurationHash": plan.Generation, "masUID": string(source.UID)}
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	b.Object["status"] = map[string]any{"runtimeGate": map[string]any{"revoked": false}}
	if err := c.Status().Update(ctx, b); err != nil {
		t.Fatal(err)
	}
	receipt := openruntime.NewReceipt(b, plan)
	receipt.Retiring = true
	if err := state.SaveReceipt(ctx, c, b, receipt); err != nil {
		t.Fatal(err)
	}
	secret := &corev1.Secret{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: "team", Name: name + "-receipt"}, secret); err != nil {
		t.Fatal(err)
	}
	secret.UID = "receipt-uid"
	if err := c.Update(ctx, secret); err != nil {
		t.Fatal(err)
	}
	admin := nativeopenshell.Deployment(b, "client", image, plan.Generation)
	if err := c.Create(ctx, admin); err != nil {
		t.Fatal(err)
	}
	result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(source)})
	if err != nil || result.RequeueAfter <= 0 {
		t.Fatalf("retirement not resumed: %v, %v", result, err)
	}
	current := &appsv1.Deployment{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(admin), current); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(current.Spec.Template.Spec.Containers[0].Command, "--kubernetes-admin") {
		t.Fatal("retirement was replaced by normal resource publication")
	}
	if err := c.Get(ctx, client.ObjectKey{Namespace: "team", Name: name + "-trust"}, &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Fatalf("trust publication occurred during retirement: %v", err)
	}
	t.Run("same identity re-enrollment rebuilds retired receipt", func(t *testing.T) {
		receipt.Sandboxes = map[string]native.Binding{}
		receipt.Retiring = false
		if err := state.SaveReceipt(ctx, c, b, receipt); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(source)}); err != nil {
			t.Fatal(err)
		}
		current, exists, err := state.ReadReceipt(ctx, c, b)
		if err != nil || !exists || len(current.Sandboxes) != len(plan.Workloads) {
			t.Fatalf("retired receipt did not recover declared workloads: %+v, %v", current, err)
		}
		for _, sandbox := range current.Sandboxes {
			if sandbox.ID != "" {
				t.Fatal("re-enrollment fabricated an upstream sandbox UUID")
			}
		}
	})
}

func TestDeletingOpenShellBindingFinalizesWithoutValidSource(t *testing.T) {
	for _, sourceExists := range []bool{false, true} {
		for _, lostReceipt := range []bool{false, true} {
			t.Run(map[bool]string{false: "missing-source", true: "invalid-source"}[sourceExists]+map[bool]string{false: "/empty", true: "/lost-receipt"}[lostReceipt], func(t *testing.T) {
				ctx := context.Background()
				r, c, _, _ := fixture.Fixture(t)
				r.Config.Installation, r.Config.WorkloadNamespaces = "installation", []string{"team"}
				if sourceExists {
					source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: r.Config.Namespace, Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"adapter": "openshell", "identity.yaml": "[invalid"}}
					if err := c.Create(ctx, source); err != nil {
						t.Fatal(err)
					}
				}
				b := kube.Object(kube.BindingGVK, "team", "binding")
				b.SetUID("binding-uid")
				b.SetFinalizers([]string{kube.Finalizer, "example.com/other-owner"})
				annotations := map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", kube.SourceAnnotation: "source", "ioc.cisco.com/openshell-source": "true"}
				if lostReceipt {
					annotations["ioc.cisco.com/openshell-receipt-issued"] = "true"
				}
				b.SetAnnotations(annotations)
				if err := c.Create(ctx, b); err != nil {
					t.Fatal(err)
				}
				b.Object["status"] = map[string]interface{}{"runtimeGate": map[string]interface{}{"revoked": false, "revision": int64(1)}}
				if err := c.Status().Update(ctx, b); err != nil {
					t.Fatal(err)
				}
				if err := c.Delete(ctx, b); err != nil {
					t.Fatal(err)
				}
				result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKey{Namespace: r.Config.Namespace, Name: "source"}})
				if (err != nil) != lostReceipt {
					t.Fatalf("retirement error = %v, lost receipt = %v", err, lostReceipt)
				}
				if result.RequeueAfter <= 0 {
					t.Fatal("deletion is not polled")
				}
				if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
					t.Fatal(err)
				}
				if slices.Contains(b.GetFinalizers(), kube.Finalizer) != lostReceipt {
					t.Fatalf("unexpected finalizers: %v", b.GetFinalizers())
				}
				if !slices.Contains(b.GetFinalizers(), "example.com/other-owner") {
					t.Fatal("removed another owner's finalizer")
				}
				if revoked, _, _ := unstructured.NestedBool(b.Object, "status", "runtimeGate", "revoked"); !revoked {
					t.Fatalf("deletion did not revoke admission: %#v", b.Object["status"])
				}
			})
		}
	}
}

func TestCanonicalOpenShellPublishesIdentityRevisionBeforeActivation(t *testing.T) {
	for _, priorRevision := range []string{"", "stale"} {
		t.Run("prior="+priorRevision, func(t *testing.T) {
			ctx := context.Background()
			r, c, dep, _ := fixture.Fixture(t)
			r.Config.Installation, r.Config.WorkloadNamespaces = "installation", []string{"team"}
			image := "example.invalid/runtime@sha256:" + strings.Repeat("a", 64)
			dep.Spec.Template.Annotations = nil
			dep.Spec.Template.Spec.Containers[0].Image = image
			dep.Spec.Template.Spec.Containers[0].Command = []string{"/bin/sleep", "3600"}
			dep.Spec.Template.Spec.Containers[0].Env = nil
			dep.Spec.Template.Spec.Containers[0].ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"/bin/true"}}}}
			if err := c.Update(ctx, dep); err != nil {
				t.Fatal(err)
			}
			source := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: r.Config.Namespace, UID: "source-uid", Labels: map[string]string{fixture.IdentityConfigLabel: "true"}, Annotations: map[string]string{"ioc.cisco.com/installation-owner": "operator/installation"}}, Data: map[string]string{"namespace": "team", "adapter": "openshell", "identity.yaml": "mas_id: canonical-mas\nworkloads:\n- workload_ref: kubernetes:team/Deployment:agent\n  kind: agent\n  agent_id: canonical-agent\n"}}
			if err := c.Create(ctx, source); err != nil {
				t.Fatal(err)
			}
			runtime := &corev1.ConfigMap{}
			if err := c.Get(ctx, client.ObjectKey{Namespace: r.Config.Namespace, Name: r.Config.RuntimeConfigMap}, runtime); err != nil {
				t.Fatal(err)
			}
			runtime.Data["OPENSHELL_CNI_QUALIFIED"] = "true"
			for _, key := range []string{"OPENSHELL_GATEWAY_IMAGE", "OPENSHELL_SANDBOX_IMAGE", "OPENSHELL_SUPERVISOR_IMAGE", "OPENSHELL_CLIENT_IMAGE", "OPENSHELL_MIDDLEWARE_IMAGE"} {
				runtime.Data[key] = image
			}
			if err := c.Update(ctx, runtime); err != nil {
				t.Fatal(err)
			}
			name := "ioc-openshell-" + fixture.Hash([]byte("installation|team|source"))[:18]
			b := kube.Object(kube.BindingGVK, "team", name)
			b.SetUID("binding-uid")
			b.SetLabels(map[string]string{kube.OwnerLabel: name})
			b.SetAnnotations(map[string]string{"ioc.cisco.com/installation-owner": "operator/installation", kube.SourceAnnotation: source.Name, "ioc.cisco.com/openshell-source": "true"})
			ids, err := reconciler.DecodeIdentity(strings.NewReader(source.Data["identity.yaml"]))
			if err != nil {
				t.Fatal(err)
			}
			revision, err := ids.Revision()
			if err != nil {
				t.Fatal(err)
			}
			plan, err := (&topology.Builder{Reader: c, Config: r.Config}).Build(ctx, source, ids, runtime.Data, name)
			if err != nil {
				t.Fatal(err)
			}
			b.Object["spec"] = map[string]any{"configurationHash": plan.Generation, "masUID": string(source.UID)}
			if priorRevision != "" {
				_ = unstructured.SetNestedField(b.Object, priorRevision, "spec", "identityRevision")
			}
			if err := c.Create(ctx, b); err != nil {
				t.Fatal(err)
			}
			b.Object["status"] = map[string]any{"runtimeGate": map[string]any{"revoked": false}}
			if err := c.Status().Update(ctx, b); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(source)}); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
				t.Fatal(err)
			}
			got, _, _ := unstructured.NestedString(b.Object, "spec", "identityRevision")
			if got != revision {
				t.Fatalf("canonical identity revision not published: got %q, want %q", got, revision)
			}
			revoked, _, _ := unstructured.NestedBool(b.Object, "status", "runtimeGate", "revoked")
			if !revoked {
				t.Fatal("canonical identity changed without revoking runtime grant")
			}
		})
	}
}
