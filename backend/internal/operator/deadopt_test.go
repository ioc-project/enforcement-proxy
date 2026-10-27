package operator

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type failWorkloadPatch struct{ client.Client }

func (c failWorkloadPatch) Patch(ctx context.Context, object client.Object, patch client.Patch, opts ...client.PatchOption) error {
	if _, ok := object.(*appsv1.Deployment); ok {
		return fmt.Errorf("injected workload patch failure")
	}
	return c.Client.Patch(ctx, object, patch, opts...)
}

func TestPartialAdoptionRetainsHashAuthorizedCleanup(t *testing.T) {
	ctx := context.Background()
	r, c, dep, _ := fixture(t)
	zero := int32(0)
	dep.Spec.Replicas = &zero
	if err := c.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	r.Client = failWorkloadPatch{c}
	_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "team", Name: "mas"}})
	if err == nil || !strings.Contains(err.Error(), "injected workload patch failure") {
		t.Fatalf("failure not exercised: %v", err)
	}
	b := Object(BindingGVK, "team", BindingName("mas", "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
		t.Fatal(err)
	}
	hash, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
	uid, _, _ := unstructured.NestedString(b.Object, "spec", "deploymentUID")
	if hash == "" || uid != string(dep.UID) {
		t.Fatal("partial adoption has no durable cleanup authorization")
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: b.GetName() + "-profile"}, &corev1.ConfigMap{}); err != nil {
		t.Fatalf("partial resource not created: %v", err)
	}
	b.SetAnnotations(map[string]string{DeAdoptAnnotation: hash})
	if err := c.Update(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, b); err != nil {
		t.Fatal(err)
	}
	r.Client = c
	reconcile(t, r)
	if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); !apierrors.IsNotFound(err) {
		t.Fatalf("authorized partial binding remains: %v", err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: b.GetName() + "-profile"}, &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
		t.Fatalf("partial resource remains: %v", err)
	}
}

func TestDeleteNeverAdoptedBindingAfterProfileRepair(t *testing.T) {
	for _, foreignFinalizer := range []bool{false, true} {
		t.Run(map[bool]string{false: "delete", true: "retain foreign finalizer"}[foreignFinalizer], func(t *testing.T) {
			ctx := context.Background()
			r, c, dep, _ := fixture(t)
			before := dep.DeepCopy()
			profile := &corev1.ConfigMap{}
			if err := c.Get(ctx, types.NamespacedName{Namespace: "operator", Name: "trusted"}, profile); err != nil {
				t.Fatal(err)
			}
			profile.Data["agent.sidecar-spec.yaml"] = "mediation: {}"
			if err := c.Update(ctx, profile); err != nil {
				t.Fatal(err)
			}
			reconcile(t, r)
			b := Object(BindingGVK, "team", BindingName("mas", "agent"))
			if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
				t.Fatal(err)
			}
			if foreignFinalizer {
				b.SetFinalizers(append(b.GetFinalizers(), "foreign.example/protect"))
				if err := c.Update(ctx, b); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Delete(ctx, b); err != nil {
				t.Fatal(err)
			}
			profile.Data["agent.sidecar-spec.yaml"] = spec
			if err := c.Update(ctx, profile); err != nil {
				t.Fatal(err)
			}
			reconcile(t, r)
			err := c.Get(ctx, client.ObjectKeyFromObject(b), b)
			if !foreignFinalizer {
				if !apierrors.IsNotFound(err) {
					t.Fatalf("never-adopted binding remains: %v, %+v", err, b.Object["status"])
				}
			} else if err != nil || contains(b.GetFinalizers(), finalizer) || !contains(b.GetFinalizers(), "foreign.example/protect") {
				t.Fatalf("incorrect finalizer cleanup: %v, %v", err, b.GetFinalizers())
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before.Spec, dep.Spec) {
				t.Fatal("never-adopted workload was mutated during cleanup")
			}
		})
	}
}

func TestEmptyHashDoesNotAuthorizeCleanupOfPartialAdoption(t *testing.T) {
	for _, state := range []string{"resource only", "workload", "ownership ledger"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			r, c, dep, _ := fixture(t)
			name := BindingName("mas", "agent")
			b := Object(BindingGVK, "team", name)
			b.Object["spec"] = map[string]interface{}{"masName": "mas", "masUID": "mas-uid", "workloadName": "agent", "deploymentUID": "", "profileName": "", "configurationHash": ""}
			b.SetFinalizers([]string{finalizer})
			if err := c.Create(ctx, b); err != nil {
				t.Fatal(err)
			}
			if state == "resource only" {
				cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name + "-profile", Namespace: "team", Labels: map[string]string{ownerLabel: name}}}
				if err := c.Create(ctx, cm); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := patchTemplate(dep, name, "partial-hash", name+"-profile", "", release(), runtimeValues()); err != nil {
					t.Fatal(err)
				}
				if state == "ownership ledger" {
					delete(dep.Spec.Template.Labels, ownerLabel)
				}
				if err := c.Update(ctx, dep); err != nil {
					t.Fatal(err)
				}
			}
			before := dep.DeepCopy()
			if err := c.Delete(ctx, b); err != nil {
				t.Fatal(err)
			}
			reconcile(t, r)
			if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
				t.Fatal(err)
			}
			if !contains(b.GetFinalizers(), finalizer) {
				t.Fatal("partial adoption was discarded without hash authorization")
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before.Spec, dep.Spec) {
				t.Fatal("partial adoption was modified without hash authorization")
			}
			if state == "resource only" {
				if err := c.Get(ctx, types.NamespacedName{Namespace: "team", Name: name + "-profile"}, &corev1.ConfigMap{}); err != nil {
					t.Fatalf("partial resource deleted: %v", err)
				}
			}
		})
	}
}

func TestHashAuthorizedDeAdoptRolloutConvergence(t *testing.T) {
	zero, one := int32(0), int32(1)
	for _, tt := range []struct {
		name     string
		replicas *int32
		status   appsv1.DeploymentStatus
		complete bool
	}{
		{name: "scaled to zero", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 2}, complete: true},
		{name: "zero unobserved generation", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 1}},
		{name: "zero terminating replicas", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1}},
		{name: "zero updated replicas", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 2, UpdatedReplicas: 1}},
		{name: "zero ready replicas", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 2, ReadyReplicas: 1}},
		{name: "zero available replicas", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 2, AvailableReplicas: 1}},
		{name: "zero unavailable replicas", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 2, UnavailableReplicas: 1}},
		{name: "zero terminating replica status", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 2, TerminatingReplicas: &one}},
		{name: "zero no terminating replicas", replicas: &zero, status: appsv1.DeploymentStatus{ObservedGeneration: 2, TerminatingReplicas: &zero}, complete: true},
		{name: "running ready", replicas: &one, status: appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}, complete: true},
		{name: "running not ready", replicas: &one, status: appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1}},
		{name: "running no updated replicas", replicas: &one, status: appsv1.DeploymentStatus{ObservedGeneration: 2}},
		{name: "default replicas not scaled to zero", status: appsv1.DeploymentStatus{ObservedGeneration: 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			r, c, dep, _ := fixture(t)
			originalProxy := `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}`
			dep.Spec.Template.Annotations[proxyConfigAnnotation] = originalProxy
			dep.Spec.Template.Spec.InitContainers = []corev1.Container{{Name: "foreign-init", Image: "foreign:init"}}
			dep.Spec.Template.Spec.Volumes = []corev1.Volume{{Name: "foreign-data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}
			if err := c.Update(ctx, dep); err != nil {
				t.Fatal(err)
			}
			reconcile(t, r)
			if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
				t.Fatal(err)
			}
			dep.Generation = 2
			dep.Spec.Replicas = tt.replicas
			if err := c.Update(ctx, dep); err != nil {
				t.Fatal(err)
			}
			dep.Status = tt.status
			if err := c.Status().Update(ctx, dep); err != nil {
				t.Fatal(err)
			}
			b := Object(BindingGVK, "team", BindingName("mas", "agent"))
			if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
				t.Fatal(err)
			}
			hash, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
			b.SetAnnotations(map[string]string{DeAdoptAnnotation: hash})
			b.SetFinalizers(append(b.GetFinalizers(), "foreign.example/protect"))
			if err := c.Update(ctx, b); err != nil {
				t.Fatal(err)
			}
			reconcile(t, r)
			if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
				t.Fatal(err)
			}
			if got := condition(b, "DeAdopted") == "True"; got != tt.complete {
				t.Fatalf("DeAdopted=%v, want %v: %+v", got, tt.complete, b.Object["status"])
			}
			if contains(b.GetFinalizers(), finalizer) == tt.complete || !contains(b.GetFinalizers(), "foreign.example/protect") {
				t.Fatalf("incorrect finalizer cleanup: %v", b.GetFinalizers())
			}
			if err := c.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
				t.Fatal(err)
			}
			template := dep.Spec.Template
			if template.Annotations["foreign"] != "keep" || template.Annotations[proxyConfigAnnotation] != originalProxy ||
				template.Annotations[ownershipAnnotation] != "" || template.Annotations[hashAnnotation] != "" || template.Labels[ownerLabel] != "" {
				t.Fatalf("ownership ledger was not restored: %+v", template.ObjectMeta)
			}
			if len(template.Spec.InitContainers) != 1 || template.Spec.InitContainers[0].Name != "foreign-init" ||
				len(template.Spec.Volumes) != 1 || template.Spec.Volumes[0].Name != "foreign-data" {
				t.Fatalf("cleanup did not preserve foreign init/volume: %+v", template.Spec)
			}
			for _, gvk := range append(resourceGVKs, corev1.SchemeGroupVersion.WithKind("ConfigMap")) {
				list := &unstructured.UnstructuredList{}
				list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
				if err := c.List(ctx, list, client.InNamespace("team"), client.MatchingLabels{ownerLabel: b.GetName()}); err != nil {
					t.Fatal(err)
				}
				if len(list.Items) != 0 {
					t.Fatalf("owned %s remains after de-adoption", gvk.Kind)
				}
			}
		})
	}
}
