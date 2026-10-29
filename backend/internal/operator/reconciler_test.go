package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/envoy"
	"reflect"
	"sort"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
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
			if err := c.Create(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "binding-profile"}}); err != nil {
				t.Fatal(err)
			}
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

// This regression catches discarded validation context and accidental disclosure
// of user-controlled values through binding conditions or warning events.
func TestReconcileReportsSafeValidationDiagnostics(t *testing.T) {
	const privateValue = "private-customer-token"
	for _, tt := range []struct {
		name, bundle, profile, reason, diagnostic string
		configure                                 func(*Config)
	}{
		{name: "bundle syntax", bundle: `{"` + privateValue + `":`, reason: "InvalidRelease", diagnostic: "valid JSON"},
		{name: "bundle unknown field", bundle: `{"` + privateValue + `":true}`, reason: "InvalidRelease", diagnostic: "unknown field"},
		{name: "bundle field type", bundle: `{"proxyImage":{"` + privateValue + `":true}}`, reason: "InvalidRelease", diagnostic: "proxyImage"},
		{name: "bundle trailing object", bundle: `{} {"` + privateValue + `":true}`, reason: "InvalidRelease", diagnostic: "one JSON object"},
		{name: "bundle qualification", bundle: `{"abiQualified":false}`, reason: "InvalidRelease", diagnostic: "ABI qualification"},
		{name: "release artifacts", configure: func(c *Config) { c.Release.ProxyImage = privateValue }, reason: "InvalidRelease", diagnostic: "immutable sha256 digests"},
		{name: "release checksum", configure: func(c *Config) { c.Release.WasmSHA256 = privateValue }, reason: "InvalidRelease", diagnostic: "Wasm file checksum"},
		{name: "operator config", configure: func(c *Config) { c.TelemetryProvider = "" }, reason: "InvalidRelease", diagnostic: "telemetry provider"},
		{name: "profile schema", profile: "mediation:\n  " + privateValue + ": true", reason: "InvalidProfile", diagnostic: "SidecarSpec YAML"},
		{name: "profile field type", profile: "mediation: " + privateValue, reason: "InvalidProfile", diagnostic: "SidecarSpec YAML"},
		{name: "profile route arrays", profile: "mediation: {}", reason: "InvalidProfile", diagnostic: "route arrays"},
		{name: "profile route metadata", profile: strings.Replace(strings.Replace(spec, "path: /ask", "path: /"+privateValue, 1), "source_agent_id: source", "source_agent_id: ''", 1), reason: "InvalidProfile", diagnostic: "inbound routes: complete CF and audit metadata"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c, dep, _ := fixture(t)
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
			if tt.profile != "" {
				profile := &corev1.ConfigMap{}
				if err := c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "trusted"}, profile); err != nil {
					t.Fatal(err)
				}
				profile.Data["agent.sidecar-spec.yaml"] = tt.profile
				if err := c.Update(context.Background(), profile); err != nil {
					t.Fatal(err)
				}
			}
			reconcile(t, r)
			binding := Object(BindingGVK, "team", BindingName("mas", "agent"))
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

type rejectLiveFieldSelectors struct{ client.Client }

func (c rejectLiveFieldSelectors) List(ctx context.Context, list client.ObjectList, options ...client.ListOption) error {
	listOptions := &client.ListOptions{}
	listOptions.ApplyOptions(options)
	if listOptions.FieldSelector != nil && !listOptions.FieldSelector.Empty() {
		return fmt.Errorf("custom field selectors require the manager cache")
	}
	return c.Client.List(ctx, list, options...)
}

// Unstructured indexed Lists must use the cache reader, even when the normal
// manager client bypasses its cache for unstructured resources.
func TestWatchMappingUsesIndexedReaderWhenLiveClientRejectsFieldSelectors(t *testing.T) {
	r, c, dep, mas := fixture(t)
	reconcile(t, r)
	profile := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "operator", Name: "trusted"}, profile); err != nil {
		t.Fatal(err)
	}
	profile.Data["agent.journal-secret"] = "writer"
	if err := c.Update(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	r.Client = rejectLiveFieldSelectors{Client: c}
	r.indexedReader = c
	for _, object := range []client.Object{
		dep,
		profile,
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "writer"}},
	} {
		requests := r.requestsForObject(context.Background(), object)
		if len(requests) != 1 || requests[0].NamespacedName != (types.NamespacedName{Namespace: "team", Name: "mas"}) {
			t.Errorf("related %T mapped to %v; want team/mas", object, requests)
		}
	}
	// Bindings must retain event routing after a MAS is removed too.
	if err := c.Delete(context.Background(), mas); err != nil {
		t.Fatal(err)
	}
	requests := r.requestsForObject(context.Background(), dep)
	if len(requests) != 1 || requests[0].NamespacedName != (types.NamespacedName{Namespace: "team", Name: "mas"}) {
		t.Errorf("orphaned workload mapped to %v; want its retained binding's MAS", requests)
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

func TestLocalApprovalCannotGrantUnknownReplacementPod(t *testing.T) {
	r, _, dep, _ := fixture(t)
	raw, _ := json.Marshal(envoy.LocalWorkloadBinding{Identity: envoy.WorkloadIdentity{MASID: "mas", SourceAgentID: "src", Namespace: dep.Namespace, DeploymentUID: string(dep.UID), ServiceAccount: "default"}, Pods: map[string][]string{"not-an-admitted-pod": {"10.0.0.2"}}})
	if err := r.validateLocalApprovals(context.Background(), dep, string(raw)); err == nil {
		t.Fatal("approved nonexistent Pod")
	}
	raw, _ = json.Marshal(envoy.LocalWorkloadBinding{Identity: envoy.WorkloadIdentity{MASID: "mas", SourceAgentID: "src", Namespace: dep.Namespace, DeploymentUID: string(dep.UID), ServiceAccount: "wrong"}})
	if err := r.validateLocalApprovals(context.Background(), dep, string(raw)); err == nil {
		t.Fatal("accepted foreign ServiceAccount")
	}
}
func TestLocalPodProtectionRejectsApplicationPrivileges(t *testing.T) {
	pod := corev1.Pod{}
	if err := validateLocalPodProtection(pod); err == nil {
		t.Fatal("empty Pod accepted")
	}
	pod.Spec.HostNetwork = true
	if err := validateLocalPodProtection(pod); err == nil {
		t.Fatal("hostNetwork accepted")
	}
}

func TestLocalApprovalsUpdateAndRevokeWithoutRollout(t *testing.T) {
	r, c, _, _ := fixture(t)
	ctx := context.Background()
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "binding-profile", Namespace: "team", Labels: map[string]string{ownerLabel: "binding"}}, Data: map[string]string{"sidecar-spec.yaml": "unchanged", "local-workload.json": "empty"}}
	if err := r.upsert(ctx, cm, "binding"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"approved", "revoked"} {
		cm.Data["local-workload.json"] = value
		if err := r.upsert(ctx, cm, "binding"); err != nil {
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

func TestLocalApprovalPinsAdmittedPodOwnerIPsAndHash(t *testing.T) {
	r, c, dep, _ := fixture(t)
	ctx := context.Background()
	r.Probe = qualificationProbe{}
	bindingName := "binding"
	dep.Spec.Template.Labels[ownerLabel] = bindingName
	controller := true
	disabled := false
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: dep.Namespace, UID: "rs-uid", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: dep.UID, Controller: &controller}}}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: dep.Namespace, UID: "pod-uid", Labels: map[string]string{ownerLabel: bindingName}, Annotations: map[string]string{hashAnnotation: "hash"}, OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}}}, Spec: corev1.PodSpec{ServiceAccountName: "default", Containers: []corev1.Container{{Name: "istio-proxy", Image: r.Config.Release.ProxyImage}, {Name: "app", SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &disabled, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}}}}, Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.2"}, {IP: "fd00::2"}}}}
	if err := c.Create(ctx, rs); err != nil {
		t.Fatal(err)
	}
	if err := c.Create(ctx, pod); err != nil {
		t.Fatal(err)
	}
	grant := envoy.LocalWorkloadBinding{BindingUID: "binding-uid", ConfigurationHash: "hash", Identity: envoy.WorkloadIdentity{MASID: "mas", SourceAgentID: "src", Namespace: dep.Namespace, DeploymentUID: string(dep.UID), ServiceAccount: "default"}, Pods: map[string][]string{string(pod.UID): {"10.0.0.2", "fd00::2"}}}
	raw, _ := json.Marshal(grant)
	if err := r.validateLocalApprovals(ctx, dep, string(raw)); err != nil {
		t.Fatal(err)
	}
	grant.ConfigurationHash = "old"
	raw, _ = json.Marshal(grant)
	if err := r.validateLocalApprovals(ctx, dep, string(raw)); err == nil {
		t.Fatal("stale configuration accepted")
	}
}
func TestProtectedVolumeAliasesCompareReferencedObjects(t *testing.T) {
	protected := corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "profile"}}}
	projected := corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "profile"}, Items: []corev1.KeyToPath{{Key: "secret", Path: "x"}}}}}}}
	if !sharesCredentialSource(protected, projected) {
		t.Fatal("projection alias missed")
	}
	if sharesCredentialSource(corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}, corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}) {
		t.Fatal("independent emptyDirs conflated")
	}
}
