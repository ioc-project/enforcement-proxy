package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

const spec = `mediation:
  inbound:
    routes:
    - path: /ask
      mas_id: mas
      source_agent_id: source
      destination_agent_id: dest
      protocol: http
      item_kind: tool_call
      operating_model: blackbox
      upstream_cluster: inbound|8080||
      allow_insecure_local: true
      activity_profile: boundary
  outbound:
    routes: []
`

func release() Release {
	digest := "@sha256:" + strings.Repeat("a", 64)
	return Release{ID: "test-release", IstioVersion: "1.29.0", EnvoyVersion: "1.37.0", ProxyImage: "registry/proxy" + digest, GoImage: "registry/go" + digest, WasmImage: "registry/wasm" + digest, WasmSHA256: strings.Repeat("b", 64), ABIQualified: true}
}
func runtimeValues() map[string]string {
	return map[string]string{"CF_ENFORCEMENT_ADDRESS": "cf:50051", "CF_ENFORCEMENT_ALLOW_PLAINTEXT": "true", "AUDIT_JOURNAL_ADDRESS": "controller:8081", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true", "MAX_MEDIATED_BODY_BYTES": "65536", "AUDIT_CAPTURE_MAX_BYTES": "1024", "AUDIT_REDACT_PATTERNS": "[]", "BOUNDARY_ACTIVITY_ENABLED": "true", "BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL": "true", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://collector:4318/v1/traces"}
}

func fixture(t *testing.T) (*Reconciler, client.Client, *appsv1.Deployment, *unstructured.Unstructured) {
	t.Helper()
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = appsv1.AddToScheme(s)
	mas := Object(MASGVK, "team", "mas")
	mas.SetUID("mas-uid")
	mas.SetAnnotations(map[string]string{ProfileAnnotation: "trusted"})
	mas.Object["spec"] = map[string]interface{}{"apps": []interface{}{map[string]interface{}{"kubernetesWorkloadName": "agent"}}}
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "team", UID: "deployment-uid"}, Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agent"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "agent"}, Annotations: map[string]string{"foreign": "keep"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "app:test"}}}}}}
	catalog := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "trusted", Namespace: "operator"}, Data: map[string]string{"agent.sidecar-spec.yaml": spec}}
	cfg := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "runtime", Namespace: "operator"}, Data: runtimeValues()}
	c := fake.NewClientBuilder().WithScheme(s).
		WithIndex(Object(MASGVK, "", ""), masWorkloadIndex, masWorkloads).
		WithIndex(Object(MASGVK, "", ""), masProfileIndex, masProfile).
		WithIndex(Object(BindingGVK, "", ""), bindingWorkloadIndex, bindingWorkload).
		WithObjects(mas, dep, catalog, cfg).WithStatusSubresource(Object(BindingGVK, "", "")).Build()
	r := &Reconciler{Client: c, Config: Config{Namespace: "operator", RuntimeConfigMap: "runtime", Release: release(), AllowInsecureDevelopment: true, TelemetryProvider: "otel"}}
	return r, c, dep, mas
}
func reconcile(t *testing.T, r *Reconciler) {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "team", Name: "mas"}}); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileCopiesProtectedProfileAndIsIdempotent(t *testing.T) {
	r, c, dep, _ := fixture(t)
	reconcile(t, r)
	got := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations["foreign"] != "keep" || got.Spec.Template.Labels["sidecar.istio.io/inject"] != "true" || len(got.Spec.Template.Spec.InitContainers) != 2 {
		t.Fatalf("bad patch: %+v", got.Spec.Template)
	}
	before, _ := json.Marshal(got.Spec)
	reconcile(t, r)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	after, _ := json.Marshal(got.Spec)
	if string(before) != string(after) {
		t.Fatal("reconcile was not idempotent")
	}
	list := &corev1.ConfigMapList{}
	_ = c.List(context.Background(), list, client.InNamespace("team"))
	if len(list.Items) != 1 || list.Items[0].Data["sidecar-spec.yaml"] != spec {
		t.Fatalf("profile changed: %+v", list.Items)
	}
	binding := Object(BindingGVK, "team", BindingName("mas", "agent"))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(binding), binding); err != nil {
		t.Fatal(err)
	}
	if len(binding.GetOwnerReferences()) != 0 || condition(binding, "Qualified") == "True" {
		t.Fatal("deployment patch falsely qualified")
	}
}

func TestFirstInjectionContainsRuntimeWithoutWaitingForIstiodCache(t *testing.T) {
	r, c, dep, _ := fixture(t)
	dep.Spec.Template.Annotations["proxy.istio.io/config"] = `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}`
	if err := c.Update(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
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
	if !contains(cfg.Stats.InclusionRegexps, `.*ioc\.audit_journal.*`) {
		t.Fatal("Istio default stats matcher hides journal qualification metrics")
	}
	if err := removeTemplate(got, BindingName("mas", "agent")); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations["proxy.istio.io/config"] != `{"concurrency":2,"proxyMetadata":{"FOREIGN":"keep"}}` {
		t.Fatal("de-adoption did not restore the original proxy config")
	}
}

func TestInvalidProfileNeverPatchesDeployment(t *testing.T) {
	r, c, dep, _ := fixture(t)
	profile := &corev1.ConfigMap{}
	_ = c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "trusted"}, profile)
	profile.Data["agent.sidecar-spec.yaml"] = "mediation: {}"
	_ = c.Update(context.Background(), profile)
	// A valid same-named tenant ConfigMap must not substitute for the protected one.
	_ = c.Create(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "trusted", Namespace: "team"}, Data: map[string]string{"agent.sidecar-spec.yaml": spec}})
	reconcile(t, r)
	got := &appsv1.Deployment{}
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	if len(got.Spec.Template.Spec.InitContainers) != 0 {
		t.Fatal("invalid catalog patched workload")
	}
}

func TestUnqualifiedReleaseAndInsecureDefaultRefuseAdoption(t *testing.T) {
	for _, kind := range []string{"abi", "plaintext"} {
		t.Run(kind, func(t *testing.T) {
			r, c, dep, _ := fixture(t)
			if kind == "abi" {
				r.Config.Release.ABIQualified = false
			} else {
				r.Config.AllowInsecureDevelopment = false
			}
			reconcile(t, r)
			got := &appsv1.Deployment{}
			_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
			if len(got.Spec.Template.Spec.InitContainers) != 0 {
				t.Fatal("invalid prerequisites patched workload")
			}
		})
	}
}

func TestOrphanRetainsAdoptionAndHashAuthorizedDeAdoptPreservesForeignFields(t *testing.T) {
	r, c, dep, mas := fixture(t)
	reconcile(t, r)
	b := Object(BindingGVK, "team", BindingName("mas", "agent"))
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(b), b)
	_ = c.Delete(context.Background(), mas)
	reconcile(t, r)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(b), b)
	if condition(b, "Qualified") != "False" {
		t.Fatalf("orphan condition missing or qualified: %+v", b.Object)
	}
	b.SetAnnotations(map[string]string{DeAdoptAnnotation: "stale"})
	_ = c.Update(context.Background(), b)
	reconcile(t, r)
	got := &appsv1.Deployment{}
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	if len(got.Spec.Template.Spec.InitContainers) != 2 {
		t.Fatal("stale hash removed mediation")
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(b), b); err != nil {
		t.Fatal(err)
	}
	hash, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
	b.SetAnnotations(map[string]string{DeAdoptAnnotation: hash})
	if err := c.Update(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	_ = c.Get(context.Background(), client.ObjectKeyFromObject(dep), got)
	if len(got.Spec.Template.Spec.InitContainers) != 0 || got.Spec.Template.Annotations["foreign"] != "keep" {
		t.Fatal("cleanup did not preserve unrelated fields")
	}
}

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
	zero, one, three := int32(0), int32(1), int32(3)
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
		{name: "partial running rollout", replicas: &three, status: appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}},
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

func TestAPIDefaultsDoNotBreakReconciliationOrCleanup(t *testing.T) {
	r, c, dep, _ := fixture(t)
	reconcile(t, r)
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
		if v := got.Spec.Template.Spec.Volumes[i].Secret; v != nil {
			v.DefaultMode = &mode
		}
	}
	if err := c.Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	if err := patchTemplate(got, BindingName("mas", "agent"), "new-hash", BindingName("mas", "agent")+"-profile", "", release(), runtimeValues()); err != nil {
		t.Fatalf("API defaults broke update: %v", err)
	}
	if err := removeTemplate(got, BindingName("mas", "agent")); err != nil {
		t.Fatalf("API defaults broke cleanup: %v", err)
	}
}

func TestBoundaryProfileRequiresEnabledRuntimeBeforePatching(t *testing.T) {
	r, c, dep, _ := fixture(t)
	values := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "runtime"}, values); err != nil {
		t.Fatal(err)
	}
	values.Data["BOUNDARY_ACTIVITY_ENABLED"] = "false"
	if err := c.Update(context.Background(), values); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	got := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	if len(got.Spec.Template.Spec.InitContainers) != 0 {
		t.Fatal("boundary profile patched without a publisher")
	}
}

func TestReconcileRestoresOwnedProfileAfterDataIsRemoved(t *testing.T) {
	r, c, _, _ := fixture(t)
	reconcile(t, r)
	cm := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: "team", Name: BindingName("mas", "agent") + "-profile"}
	if err := c.Get(context.Background(), key, cm); err != nil {
		t.Fatal(err)
	}
	cm.Data = nil
	if err := c.Update(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	if err := c.Get(context.Background(), key, cm); err != nil {
		t.Fatal(err)
	}
	if cm.Data["sidecar-spec.yaml"] != spec {
		t.Fatal("owned profile was not restored")
	}
}

type qualificationProbe struct{}

func (qualificationProbe) Check(context.Context, corev1.Pod, Release) (bool, bool, error) {
	return true, true, nil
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
			r, c, dep, _ := fixture(t)
			r.Probe = qualificationProbe{}
			dep.Generation = 2
			dep.Spec.Replicas = tt.desired
			dep.Status = appsv1.DeploymentStatus{ObservedGeneration: tt.observed, Replicas: tt.replicas, UpdatedReplicas: tt.replicas, ReadyReplicas: tt.replicas}
			for i := 0; i < tt.pods; i++ {
				pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: fmt.Sprintf("agent-%d", i), Labels: map[string]string{ownerLabel: "binding"}, Annotations: map[string]string{hashAnnotation: "hash"}}, Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
				if err := c.Create(context.Background(), pod); err != nil {
					t.Fatal(err)
				}
			}
			ready, journal, err := r.qualify(context.Background(), dep, "binding", "hash")
			if err != nil || (ready && journal) != tt.want {
				t.Fatalf("qualification = %v, %v, %v; want %v", ready, journal, err, tt.want)
			}
		})
	}
}

func TestSelectedReleaseBundleUpdatesAndInvalidBundleFailsClosed(t *testing.T) {
	ctx := context.Background()
	r, c, dep, _ := fixture(t)
	r.Config.ReleaseBundleConfigMap = "selected-release"
	bundle := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "selected-release", Namespace: "operator"}}
	setBundle := func(value Release) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		bundle.Data = map[string]string{"bundle.json": string(raw)}
	}
	setBundle(release())
	if err := c.Create(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	got := &appsv1.Deployment{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	originalHash := got.Spec.Template.Annotations[hashAnnotation]
	next := release()
	next.ID = "next-release"
	next.ProxyImage = "registry/proxy@sha256:" + strings.Repeat("c", 64)
	setBundle(next)
	if err := c.Update(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Template.Annotations[hashAnnotation] == originalHash || got.Spec.Template.Annotations["sidecar.istio.io/proxyImage"] != next.ProxyImage {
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
	reconcile(t, r)
	if err := c.Get(ctx, client.ObjectKeyFromObject(dep), got); err != nil {
		t.Fatal(err)
	}
	b := Object(BindingGVK, "team", BindingName("mas", "agent"))
	if err := c.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, &got.Spec) || condition(b, "Qualified") != "False" || condition(b, "ProfileResolved") != "False" {
		t.Fatal("invalid selected bundle did not fail closed")
	}
}

func TestWatchEventsEnqueueOnlyAffectedMAS(t *testing.T) {
	r, c, dep, mas := fixture(t)
	r.Config.ReleaseBundleConfigMap = "selected-release"
	profile := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "trusted"}, profile); err != nil {
		t.Fatal(err)
	}
	profile.Data["agent.journal-secret"] = "writer"
	if err := c.Update(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	other := mas.DeepCopy()
	other.SetName("other")
	other.SetResourceVersion("")
	other.SetUID("other-uid")
	other.SetAnnotations(map[string]string{ProfileAnnotation: "other-profile"})
	other.Object["spec"] = map[string]interface{}{"apps": []interface{}{map[string]interface{}{"kubernetesWorkloadName": "other-agent"}}}
	if err := c.Create(ctx, other); err != nil {
		t.Fatal(err)
	}
	reconcile(t, r)
	foreign := Object(resourceGVKs[0], "team", "foreign-selector")
	foreign.Object["spec"] = map[string]interface{}{"workloadSelector": map[string]interface{}{"labels": map[string]interface{}{"app": "agent"}}}
	for _, tt := range []struct {
		name   string
		object client.Object
		want   []string
	}{
		{name: "matching foreign Istio selector", object: foreign, want: []string{"team/mas"}},
		{name: "owned pod", object: &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "agent-pod", Namespace: "team", Labels: map[string]string{ownerLabel: BindingName("mas", "agent")}}}, want: []string{"team/mas"}},
		{name: "unrelated pod", object: &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: "team"}}},
		{name: "workload deployment", object: dep, want: []string{"team/mas"}},
		{name: "referenced secret", object: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "writer", Namespace: "team"}}, want: []string{"team/mas"}},
		{name: "same secret in other namespace", object: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "writer", Namespace: "elsewhere"}}},
		{name: "unrelated secret", object: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: "team"}}},
		{name: "selected profile", object: &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "trusted", Namespace: "operator"}}, want: []string{"team/mas"}},
		{name: "unselected config", object: &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: "operator"}}},
		{name: "selected bundle", object: &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "selected-release", Namespace: "operator"}}, want: []string{"team/mas", "team/other"}},
		{name: "runtime", object: &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "runtime", Namespace: "operator"}}, want: []string{"team/mas", "team/other"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := r.requestsForObject(ctx, tt.object)
			got := []string{}
			for _, request := range requests {
				got = append(got, request.String())
			}
			sort.Strings(got)
			if !reflect.DeepEqual(got, append([]string{}, tt.want...)) {
				t.Fatalf("requests = %v; want %v", got, tt.want)
			}
		})
	}
}

// TestOperatorKubernetesLifecycle is opt-in because it creates a temporary
// namespace on an existing cluster. It installs no CRDs or mesh components.
// Its successful Probe only isolates controller convergence; it proves no
// deployed Envoy, journal, transport security, or policy qualification.
func TestOperatorKubernetesLifecycle(t *testing.T) {
	kubeContext := os.Getenv("TEST_OPERATOR_KUBECONTEXT")
	if kubeContext == "" {
		t.Skip("set TEST_OPERATOR_KUBECONTEXT to qualify the real API/cache/watch/RBAC path")
	}
	if _, err := exec.LookPath("helm"); err != nil {
		t.Fatal("Helm is required to use the chart's actual operator RBAC")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	adminConfig, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	admin, err := client.New(adminConfig, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	// Discovery and existing CRD checks precede the first mutation.
	for _, gvk := range append([]schema.GroupVersionKind{MASGVK, BindingGVK}, resourceGVKs...) {
		if _, err := admin.RESTMapper().RESTMapping(gvk.GroupKind(), gvk.Version); err != nil {
			t.Fatalf("existing %s CRD required: %v", gvk.Kind, err)
		}
	}
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "ioc-operator-qualification-", Labels: map[string]string{"istio-injection": "disabled"}}}
	if err := admin.Create(ctx, namespace); err != nil {
		t.Fatal(err)
	}
	ns := namespace.Name
	t.Logf("context=%s isolated_namespace=%s", kubeContext, ns)
	managerCtx, stopManager := context.WithCancel(ctx)
	var managerDone chan error
	t.Cleanup(func() {
		stopManager()
		if managerDone != nil {
			select {
			case err := <-managerDone:
				if err != nil {
					t.Errorf("manager shutdown: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Error("manager did not stop")
			}
		}
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cleanupCancel()
		bindings := &unstructured.UnstructuredList{}
		bindings.SetGroupVersionKind(BindingGVK.GroupVersion().WithKind("MediationBindingList"))
		if err := admin.List(cleanupCtx, bindings, client.InNamespace(ns)); err != nil {
			t.Errorf("list cleanup bindings: %v", err)
		} else {
			for i := range bindings.Items {
				bindings.Items[i].SetFinalizers(nil)
				if err := admin.Update(cleanupCtx, &bindings.Items[i]); err != nil {
					t.Errorf("clear isolated test finalizers: %v", err)
				}
			}
		}
		if err := admin.DeleteAllOf(cleanupCtx, &corev1.Pod{}, client.InNamespace(ns), client.GracePeriodSeconds(0)); err != nil {
			t.Errorf("delete isolated test Pods: %v", err)
		}
		if err := admin.Delete(cleanupCtx, namespace); err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete namespace: %v", err)
			return
		}
		if err := wait.PollUntilContextCancel(cleanupCtx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
			err := admin.Get(ctx, types.NamespacedName{Name: ns}, &corev1.Namespace{})
			if apierrors.IsNotFound(err) {
				return true, nil
			}
			return false, err
		}); err != nil {
			t.Errorf("namespace cleanup: %v", err)
		} else {
			t.Logf("removed isolated namespace %s", ns)
		}
	})

	serviceAccount := installQualificationRBAC(t, ctx, admin, ns)
	kube, err := kubernetes.NewForConfig(adminConfig)
	if err != nil {
		t.Fatal(err)
	}
	expiration := int64(600)
	token, err := kube.CoreV1().ServiceAccounts(ns).CreateToken(ctx, serviceAccount, &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &expiration}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	restrictedConfig := rest.CopyConfig(adminConfig)
	restrictedConfig.BearerToken = token.Status.Token
	restrictedConfig.BearerTokenFile, restrictedConfig.Username, restrictedConfig.Password = "", "", ""
	restrictedConfig.CertFile, restrictedConfig.KeyFile = "", ""
	restrictedConfig.CertData, restrictedConfig.KeyData = nil, nil
	restrictedConfig.ExecProvider, restrictedConfig.AuthProvider = nil, nil
	restrictedConfig.Impersonate = rest.ImpersonationConfig{}
	restricted, err := client.New(restrictedConfig, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	if err := restricted.Get(ctx, types.NamespacedName{Namespace: "default", Name: "outside-scope"}, &corev1.ConfigMap{}); !apierrors.IsForbidden(err) {
		t.Fatalf("cross-namespace ConfigMap access = %v; want Forbidden", err)
	}
	if err := restricted.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "write-forbidden"}}); !apierrors.IsForbidden(err) {
		t.Fatalf("operator Secret creation = %v; want Forbidden", err)
	}
	t.Log("chart ServiceAccount RBAC denies out-of-scope ConfigMap reads and Secret writes")

	bundleRaw, err := json.Marshal(release())
	if err != nil {
		t.Fatal(err)
	}
	bundle := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "release"}, Data: map[string]string{"bundle.json": string(bundleRaw)}}
	for _, object := range []client.Object{
		bundle,
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "runtime"}, Data: runtimeValues()},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "trusted"}, Data: map[string]string{"agent.sidecar-spec.yaml": spec}},
	} {
		if err := admin.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "agent"}, Spec: appsv1.DeploymentSpec{Paused: true, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agent"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "agent"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "registry.invalid/qualification:unused"}}}}}}
	if err := admin.Create(ctx, dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 || dep.Spec.Template.Spec.DNSPolicy != corev1.DNSClusterFirst {
		t.Fatal("real API did not default Deployment replicas/DNS policy")
	}
	mas := Object(MASGVK, ns, "mas")
	mas.SetAnnotations(map[string]string{ProfileAnnotation: "trusted"})
	mas.Object["spec"] = map[string]interface{}{"name": "Operator controller qualification", "apps": []interface{}{map[string]interface{}{"name": "agent", "type": "agent", "baseUrl": map[string]interface{}{"scheme": "http", "host": "agent:8080"}, "kubernetesWorkloadName": "agent"}}}
	if err := admin.Create(ctx, mas); err != nil {
		t.Fatal(err)
	}
	ctrl.SetLogger(logr.FromSlogHandler(slog.NewTextHandler(os.Stderr, nil)))
	manager, err := ctrl.NewManager(restrictedConfig, ctrl.Options{Scheme: scheme, Cache: cache.Options{DefaultNamespaces: map[string]cache.Config{ns: {}}}, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: "0"})
	if err != nil {
		t.Fatal(err)
	}
	visits := make(chan types.NamespacedName, 1000)
	partialSeen := make(chan struct{}, 1)
	r := &Reconciler{Client: qualificationObservedClient{Client: manager.GetClient(), visits: visits, partialSeen: partialSeen}, Config: Config{Namespace: ns, RuntimeConfigMap: "runtime", ReleaseBundleConfigMap: "release", TelemetryProvider: "otel", AllowInsecureDevelopment: true}, Probe: qualificationProbe{}}
	if err := r.SetupWithManager(manager); err != nil {
		t.Fatal(err)
	}
	managerDone = make(chan error, 1)
	go func() { managerDone <- manager.Start(managerCtx) }()
	if !manager.GetCache().WaitForCacheSync(ctx) {
		t.Fatal("manager cache failed to synchronize")
	}
	binding := Object(BindingGVK, ns, BindingName("mas", "agent"))
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		diagnosticCtx, diagnosticCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer diagnosticCancel()
		currentMAS := Object(MASGVK, ns, "mas")
		masErr := admin.Get(diagnosticCtx, client.ObjectKeyFromObject(currentMAS), currentMAS)
		currentBinding := Object(BindingGVK, ns, binding.GetName())
		bindingErr := admin.Get(diagnosticCtx, client.ObjectKeyFromObject(currentBinding), currentBinding)
		t.Logf("reconcile visits=%d MAS=%v MAS_error=%v binding=%v binding_error=%v", len(visits), currentMAS.Object["spec"], masErr, currentBinding.Object["status"], bindingErr)
	})
	liveEventually(t, ctx, "adoption through cache/index/watch and chart RBAC", func() (bool, error) {
		if err := admin.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
			return false, err
		}
		return dep.Spec.Template.Annotations[hashAnnotation] != "", nil
	})
	firstHash := dep.Spec.Template.Annotations[hashAnnotation]
	if dep.Spec.Template.Spec.InitContainers[0].TerminationMessagePolicy == "" {
		t.Fatal("real API did not default owned init container fields")
	}
	t.Log("real API defaults and cache-driven adoption converged")
	profile := &corev1.ConfigMap{}
	profileKey := types.NamespacedName{Namespace: ns, Name: binding.GetName() + "-profile"}
	if err := admin.Get(ctx, profileKey, profile); err != nil {
		t.Fatal(err)
	}
	profile.Data = nil
	if err := admin.Update(ctx, profile); err != nil {
		t.Fatal(err)
	}
	liveEventually(t, ctx, "nil-data owned ConfigMap drift repair", func() (bool, error) {
		if err := admin.Get(ctx, profileKey, profile); err != nil {
			return false, err
		}
		return profile.Data["sidecar-spec.yaml"] == spec, nil
	})
	t.Log("owned ConfigMap nil-data drift recovered through its watch")
	next := release()
	next.ID, next.ProxyImage = "next-release", "registry/proxy@sha256:"+strings.Repeat("c", 64)
	bundleRaw, err = json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	bundle.Data["bundle.json"] = string(bundleRaw)
	if err := admin.Update(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	liveEventually(t, ctx, "same-name release bundle watch rollout", func() (bool, error) {
		if err := admin.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
			return false, err
		}
		return dep.Spec.Template.Annotations[hashAnnotation] != firstHash && dep.Spec.Template.Annotations["sidecar.istio.io/proxyImage"] == next.ProxyImage, nil
	})
	t.Log("selected mutable release ConfigMap update changed the workload artifact/hash without operator restart")

	// Wait for own resource-change events to drain before checking unrelated
	// events. The production periodic requeue is 30 seconds.
	quiet := time.NewTimer(500 * time.Millisecond)
	defer quiet.Stop()
quietLoop:
	for {
		select {
		case <-visits:
			if !quiet.Stop() {
				select {
				case <-quiet.C:
				default:
				}
			}
			quiet.Reset(500 * time.Millisecond)
		case <-quiet.C:
			break quietLoop
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	other := dep.DeepCopy()
	other.ObjectMeta = metav1.ObjectMeta{Namespace: ns, Name: "unrelated"}
	other.Spec.Template.Labels = map[string]string{"app": "unrelated"}
	other.Spec.Selector.MatchLabels = map[string]string{"app": "unrelated"}
	other.Spec.Template.Annotations = nil
	other.Spec.Template.Spec.InitContainers = nil
	other.Spec.Template.Spec.Volumes = nil
	other.Status = appsv1.DeploymentStatus{}
	unrelated := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "unrelated", Labels: map[string]string{"sidecar.istio.io/inject": "false"}}, Spec: corev1.PodSpec{SchedulerName: "qualification-no-scheduler", Containers: []corev1.Container{{Name: "unused", Image: "registry.invalid/qualification:unused"}}}}
	for _, object := range []client.Object{unrelated, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "unrelated"}}, other} {
		if err := admin.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	liveEventually(t, ctx, "unrelated Pod reaching the real cache", func() (bool, error) {
		err := manager.GetClient().Get(ctx, client.ObjectKeyFromObject(unrelated), &corev1.Pod{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	})
	select {
	case request := <-visits:
		t.Fatalf("unrelated Pod/Secret/Deployment enqueued %s", request)
	case <-time.After(time.Second):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	t.Log("unrelated Pod, Secret and Deployment watch events did not enqueue the MAS")

	// A synthetic ready Pod and successful test Probe make the 1/3 case able
	// to expose a controller bug. The Deployment is paused, so no real proxy
	// is scheduled and no deployed proxy/journal evidence is claimed.
	three := int32(3)
	if err := admin.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
		t.Fatal(err)
	}
	dep.Spec.Replicas = &three
	if err := admin.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	pod := unrelated.DeepCopy()
	pod.ObjectMeta = metav1.ObjectMeta{Namespace: ns, Name: "partial-ready", Labels: map[string]string{ownerLabel: binding.GetName(), "sidecar.istio.io/inject": "false"}, Annotations: map[string]string{hashAnnotation: dep.Spec.Template.Annotations[hashAnnotation]}}
	if err := admin.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	if err := admin.Status().Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	liveEventually(t, ctx, "ready synthetic Pod reaching cache", func() (bool, error) {
		cached := &corev1.Pod{}
		if err := manager.GetClient().Get(ctx, client.ObjectKeyFromObject(pod), cached); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		return len(cached.Status.Conditions) == 1 && cached.Status.Conditions[0].Status == corev1.ConditionTrue, nil
	})
	liveEventually(t, ctx, "controller observing partial 1/3 rollout", func() (bool, error) {
		if err := admin.Get(ctx, client.ObjectKeyFromObject(dep), dep); err != nil {
			return false, err
		}
		dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
		if err := admin.Status().Update(ctx, dep); err != nil {
			if apierrors.IsConflict(err) {
				return false, nil
			}
			return false, err
		}
		select {
		case <-partialSeen:
			return true, nil
		default:
			return false, nil
		}
	})
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		if err := admin.Get(ctx, client.ObjectKeyFromObject(binding), binding); err != nil {
			t.Fatal(err)
		}
		if condition(binding, "ProfileResolved") != "True" || condition(binding, "DeploymentPatched") != "True" {
			t.Fatalf("partial rollout did not reach qualification: %v", binding.Object["status"])
		}
		if condition(binding, "Qualified") != "False" {
			t.Fatal("partial 1/3 rollout qualified")
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	t.Log("actual reconciler observed a 1/3 rollout and held qualification false despite successful test Probe")
}

type qualificationObservedClient struct {
	client.Client
	visits      chan types.NamespacedName
	partialSeen chan struct{}
}

func (c qualificationObservedClient) Create(ctx context.Context, object client.Object, options ...client.CreateOption) error {
	err := c.Client.Create(ctx, object, options...)
	if err != nil {
		slog.Warn("qualification API create failed", "kind", object.GetObjectKind().GroupVersionKind().Kind, "object", client.ObjectKeyFromObject(object), "error", err)
	}
	return err
}

func (c qualificationObservedClient) Get(ctx context.Context, key client.ObjectKey, object client.Object, options ...client.GetOption) error {
	err := c.Client.Get(ctx, key, object, options...)
	if err == nil && object.GetObjectKind().GroupVersionKind() == MASGVK {
		select {
		case c.visits <- key:
		default:
		}
	}
	if dep, ok := object.(*appsv1.Deployment); err == nil && ok && dep.Spec.Replicas != nil && *dep.Spec.Replicas == 3 && dep.Status.Replicas == 1 && dep.Status.ReadyReplicas == 1 && dep.Status.UpdatedReplicas == 1 && dep.Status.ObservedGeneration >= dep.Generation {
		select {
		case c.partialSeen <- struct{}{}:
		default:
		}
	}
	return err
}

func liveEventually(t *testing.T, ctx context.Context, description string, condition func() (bool, error)) {
	t.Helper()
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 15*time.Second, true, func(context.Context) (bool, error) { return condition() }); err != nil {
		t.Fatalf("%s: %v", description, err)
	}
}

func installQualificationRBAC(t *testing.T, ctx context.Context, admin client.Client, namespace string) string {
	t.Helper()
	chart := filepath.Join("..", "..", "..", "deployments", "helm", "ioc-enforcement-proxy")
	command := exec.CommandContext(ctx, "helm", "template", "qualification", chart, "--namespace", namespace, "-f", filepath.Join(chart, "tests", "operator-values.yaml"), "--set-json", `operator.workloadNamespaces=["`+namespace+`"]`)
	raw, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("render actual operator RBAC: %v: %s", err, raw)
	}
	decoder := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
	serviceAccount := ""
	for {
		object := &unstructured.Unstructured{}
		err := decoder.Decode(object)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch object.GetKind() {
		case "ServiceAccount":
			serviceAccount = object.GetName()
		case "Role", "RoleBinding":
		default:
			continue
		}
		if object.GetNamespace() == "" {
			object.SetNamespace(namespace)
		}
		if object.GetNamespace() != namespace {
			t.Fatalf("RBAC escaped isolated namespace: %s", object.GetNamespace())
		}
		if err := admin.Create(ctx, object); err != nil {
			t.Fatal(err)
		}
	}
	if serviceAccount == "" {
		t.Fatal("operator chart did not render its ServiceAccount")
	}
	return serviceAccount
}
