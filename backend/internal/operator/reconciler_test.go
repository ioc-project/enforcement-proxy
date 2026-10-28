package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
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
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(mas, dep, catalog, cfg).WithStatusSubresource(Object(BindingGVK, "", "")).Build()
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
